"""The helper's channel, launch modes, probe and eval, against a stub frappe."""

import json
import platform
import time

from conftest import HELPER

SITE = {"sites_dir": ".", "site": "a.localhost"}


def eval_request(code: str, **args) -> dict:
    return {**SITE, "verb": "eval", "args": {"code": code, **args}}


def test_user_output_stays_on_stdout_and_the_reply_on_fd3(helper):
    run = helper(eval_request("print('hello')"))

    assert run.status == 0
    assert run.stdout == "hello\n"
    assert run.reply_file == b""
    assert run.fd3 == b'{"ok":true,"channel":"fd3","data":null}\n'


def test_eval_connects_commits_and_destroys_in_order(helper, tmp_path):
    run = helper(eval_request("frappe.record('user code', user=frappe.local.user)"))

    assert run.reply["ok"] is True
    assert run.event_names == [
        "init",
        "connect",
        "set_user",
        "user code",
        "commit",
        "destroy",
    ]
    init = run.events[0]
    assert init["site"] == "a.localhost"
    assert init["sites_path"] == "."
    assert init["cwd"] == str(tmp_path)
    assert run.events[3]["user"] == "Administrator"


def test_eval_runs_as_the_requested_user(helper):
    run = helper({**eval_request("pass"), "user": "dev@example.com"})

    assert run.events[2] == {"event": "set_user", "user": "dev@example.com"}


def test_eval_runs_user_code_as_main_with_devnull_on_stdin(helper):
    code = (
        "import os, sys\n"
        "print(__name__, os.path.samestat(os.fstat(0), os.stat(os.devnull)),"
        " repr(sys.stdin.read()))"
    )

    run = helper(eval_request(code))

    assert run.stdout == "__main__ True ''\n"


def test_user_code_never_sees_the_reply_variables(helper):
    code = (
        "import os\nprint(sorted(k for k in os.environ if k.startswith('WEG_REPLY')))"
    )

    run = helper(eval_request(code))

    assert run.stdout == "[]\n"


def test_eval_error_rolls_back_and_reports_the_exception(helper):
    run = helper(eval_request("undefined_name", filename="script.py"))

    assert run.status == 1
    reply = run.reply
    assert reply["ok"] is False
    assert reply["channel"] == "fd3"
    assert reply["error"]["type"] == "NameError"
    assert "undefined_name" in reply["error"]["message"]
    assert 'File "script.py", line 1' in reply["error"]["traceback"]
    assert "rollback" in run.event_names
    assert "commit" not in run.event_names
    assert run.event_names[-1] == "destroy"


def test_an_empty_exception_message_falls_back_to_the_message_log(helper):
    code = (
        "frappe.local.message_log.append({'message': '<b>Not</b> allowed '})\n"
        "raise ValueError"
    )

    run = helper(eval_request(code))

    assert run.reply["error"]["type"] == "ValueError"
    assert run.reply["error"]["message"] == "Not allowed"


def test_an_empty_exception_with_no_messages_reports_its_type(helper):
    run = helper(eval_request("raise ValueError"))

    assert run.reply["error"]["message"] == "ValueError"


def test_a_syntax_error_never_connects(helper):
    run = helper(eval_request("def"))

    assert run.reply["error"]["type"] == "SyntaxError"
    assert run.events == []


def test_unknown_verb_is_a_usage_error(helper):
    run = helper({"verb": "nope"})

    assert run.status == 1
    assert run.reply["error"]["type"] == "WegUsageError"
    assert run.reply["error"]["message"] == "unknown verb: 'nope'"


def test_an_empty_request_is_a_usage_error(helper):
    run = helper()

    assert run.reply["error"]["type"] == "WegUsageError"


def test_closed_fd3_sends_the_reply_to_the_file(helper):
    run = helper(eval_request("print('hello')"), fd3="closed")

    assert run.status == 0
    assert run.stdout == "hello\n"
    assert run.fd3 == b""
    assert run.reply_file == b'{"ok":true,"channel":"file","data":null}\n'


def test_a_fifo_with_the_wrong_inode_is_left_open_and_unused(helper):
    code = "import os, stat\nprint(stat.S_ISFIFO(os.fstat(3).st_mode))"

    run = helper(eval_request(code), fd3="wrong-fifo")

    assert run.stdout == "True\n"
    assert run.fd3 == b""
    assert run.reply["channel"] == "file"


def test_devnull_on_fd3_sends_the_reply_to_the_file(helper):
    run = helper({"verb": "probe"}, fd3="devnull")

    assert run.fd3 == b""
    assert run.reply["data"]["channel"] == "file"


def test_the_reply_file_holds_only_the_reply(helper):
    run = helper({"verb": "probe"}, fd3="closed", reply_file=b"x" * 4096)

    assert run.reply_file.count(b"\n") == 1
    assert run.reply["ok"] is True


def test_no_channel_exits_3_before_running_anything(helper):
    run = helper(eval_request("print('ran')"), fd3="closed", reply_file=None)

    assert run.status == 3
    assert run.stdout == ""
    assert run.stderr == "weg helper: no reply channel\n"
    assert run.events == []


def test_probe_needs_no_frappe(helper):
    run = helper({"verb": "probe"}, frappe=False)

    assert run.status == 0
    assert run.reply == {
        "ok": True,
        "channel": "fd3",
        "data": {"channel": "fd3", "python": platform.python_version()},
    }


def test_the_reply_fd_is_not_inherited_by_user_children(helper):
    code = (
        "import subprocess\n"
        "subprocess.Popen(['sleep', '5'], close_fds=False,"
        " stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)"
    )

    started = time.monotonic()
    run = helper(eval_request(code))

    assert run.reply["ok"] is True
    assert time.monotonic() - started < 4


def test_bench_mode_passes_argv_and_cwd_untouched(helper, tmp_path):
    sites_dir = tmp_path / "bench" / "sites"
    sites_dir.mkdir(parents=True)
    out = tmp_path / "bench-out.json"
    args = [
        "--site",
        "a.localhost",
        "execute",
        "x.y",
        "--kwargs",
        '{"p": "$HOME `id`  two  spaces"}',
    ]

    run = helper(
        fd3="closed",
        reply_file=None,
        env={
            "WEG_FRAPPE_ARGV": json.dumps([str(sites_dir), *args]),
            "WEG_STUB_BENCH_OUT": str(out),
            "WEG_STUB_BENCH_EXIT": "4",
        },
    )

    assert run.status == 4
    assert json.loads(out.read_text()) == {
        "argv": args,
        "cwd": str(sites_dir),
        "launch_env_left": False,
    }


def test_exec_mode_runs_the_program_in_cwd_with_argv_intact(helper, tmp_path):
    workdir = tmp_path / "work dir"
    workdir.mkdir()
    argv = ["sh", "-c", 'pwd -P; printf "%s\\n" "$@"', "sh", "a  b", "$HOME `id`"]

    run = helper(
        fd3="closed",
        reply_file=None,
        env={"WEG_EXEC_ARGV": json.dumps({"cwd": str(workdir), "argv": argv})},
    )

    assert run.status == 0
    assert run.stdout == f"{workdir.resolve()}\na  b\n$HOME `id`\n"


def test_exec_mode_reports_a_missing_program_with_127(helper, tmp_path):
    launch = {"cwd": str(tmp_path), "argv": ["weg-no-such-program", "x"]}

    run = helper(
        fd3="closed", reply_file=None, env={"WEG_EXEC_ARGV": json.dumps(launch)}
    )

    assert run.status == 127
    assert run.stderr == "weg: weg-no-such-program: No such file or directory\n"


def test_the_source_can_pass_through_devbox_as_python_c():
    """devbox run evaluates its arguments, which would expand $ and backticks."""
    source = HELPER.read_text()

    assert "$" not in source
    assert "`" not in source
