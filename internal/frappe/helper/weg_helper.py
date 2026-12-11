"""Run one weg request inside a bench's Python and reply with one JSON line.

weg starts this file with the bench's interpreter, behind devbox or uv when
the bench uses them. The environment picks the mode at startup:

1. WEG_FRAPPE_ARGV (a JSON array [sites_dir, *args]) runs Frappe's bench
   helper with those arguments from sites_dir.
2. WEG_EXEC_ARGV (JSON {"cwd": ..., "argv": [...]}) replaces this process
   with argv, started in cwd.
3. Otherwise a JSON request arrives on stdin and the reply goes to fd 3 when
   weg's pipe is there, else to the file named by WEG_REPLY_FILE.

The data verbs (get, list, insert, update, delete, call, query) send
whatever Frappe or an app prints to stderr, so their output is the reply
alone; eval leaves stdout to the user's code.

Arguments always travel as data in the environment or on stdin, because
devbox evaluates its own arguments. stdout and stderr belong to the user's
code and to Frappe; weg reads only the reply.
"""

import contextlib
import importlib
import json
import os
import platform
import re
import runpy
import stat
import sys
import traceback
from typing import NoReturn

FRAPPE_ARGV_ENV = "WEG_FRAPPE_ARGV"
EXEC_ARGV_ENV = "WEG_EXEC_ARGV"
REPLY_FD_INO_ENV = "WEG_REPLY_FD_INO"
REPLY_FILE_ENV = "WEG_REPLY_FILE"

REPLY_FD = 3
EXIT_ERROR = 1
EXIT_NO_CHANNEL = 3
EXIT_EXEC_FAILED = 127

DEFAULT_USER = "Administrator"
DEFAULT_FILENAME = "<weg py>"
HTML_TAG = re.compile(r"<[^>]+>")

READ_ONLY_KEYWORDS = frozenset(
    {"select", "show", "describe", "desc", "explain", "with"}
)
# MariaDB's ER_CANT_EXECUTE_IN_READ_ONLY_TRANSACTION.
ER_READ_ONLY_TRANSACTION = 1792
# String literals and quoted names match first, so a comment marker inside
# one is not taken for a comment. "--" is a comment only before whitespace,
# and /*! */ and /*M! */ are executed, so neither of those is dropped.
SQL_TOKEN = re.compile(
    r"'(?:[^'\\]|\\.)*'|\"(?:[^\"\\]|\\.)*\"|\x60[^\x60]*\x60"
    r"|/\*(?!!|M!).*?\*/|--(?=\s|\Z)[^\n]*|#[^\n]*",
    re.DOTALL,
)
QUOTES = "'\"\x60"
FIRST_WORD = re.compile(r"[a-z_]+")
INTO_FILE = re.compile(r"\binto\s+(?:outfile|dumpfile)\b")


class WegUsageError(Exception):
    """The request names a verb or arguments the helper does not know."""


class WegReadOnlyError(Exception):
    """A query that can write, sent without --write."""


class ReplyChannel:
    """Where the one reply line goes: weg's pipe on fd 3, else the reply file."""

    def __init__(self, fd: int | None, path: str) -> None:
        self.fd = fd
        self.path = path

    @classmethod
    def claim(cls) -> "ReplyChannel":
        """Take fd 3 if it is weg's pipe; exit 3 when no channel is left."""
        expected_inode = os.environ.pop(REPLY_FD_INO_ENV, "")
        channel = cls(take_reply_fd(expected_inode), os.environ.pop(REPLY_FILE_ENV, ""))
        if channel.fd is None and not channel.path:
            print("weg helper: no reply channel", file=sys.stderr)
            sys.exit(EXIT_NO_CHANNEL)
        return channel

    @property
    def name(self) -> str:
        return "file" if self.fd is None else "fd3"

    def send(self, line: bytes) -> None:
        if self.fd is None:
            self.write_file(line)
            return
        self.write_fd(line)

    def write_fd(self, line: bytes) -> None:
        pending = memoryview(line)
        with contextlib.suppress(BrokenPipeError):
            while pending:
                pending = pending[os.write(self.fd, pending) :]
        os.close(self.fd)

    def write_file(self, line: bytes) -> None:
        with open(self.path, "wb") as reply_file:
            reply_file.write(line)


class Request:
    """One decoded request, answered once on its channel."""

    def __init__(self, body: dict, channel: ReplyChannel) -> None:
        self.body = body
        self.channel = channel
        self.message_log: list = []

    @property
    def verb(self) -> str:
        return self.body.get("verb") or ""

    @property
    def args(self) -> dict:
        return self.body.get("args") or {}

    def answer(self) -> int:
        """Run the verb and send its reply; return the exit status."""
        try:
            line = self.encode(
                {"ok": True, "channel": self.channel.name, "data": self.run_verb()}
            )
        except Exception as error:  # every failure becomes the reply
            self.channel.send(self.encode(self.failure(error)))
            return EXIT_ERROR
        self.channel.send(line)
        return 0

    def run_verb(self) -> object:
        return VERBS.get(self.verb, reject_verb)(self)

    def failure(self, error: Exception) -> dict:
        return {
            "ok": False,
            "channel": self.channel.name,
            "error": {
                "type": type(error).__name__,
                "message": self.describe(error),
                "traceback": traceback.format_exc(),
            },
        }

    def describe(self, error: Exception) -> str:
        return str(error).strip() or self.last_message() or type(error).__name__

    def last_message(self) -> str:
        if not self.message_log:
            return ""
        entry = self.message_log[-1]
        text = entry.get("message", "") if isinstance(entry, dict) else entry
        return HTML_TAG.sub("", str(text)).strip()

    @contextlib.contextmanager
    def site(self):
        """Connect to the request's site; commit on success, roll back on error."""
        os.chdir(self.body["sites_dir"])
        frappe = importlib.import_module("frappe")
        frappe.init(site=self.body["site"], sites_path=".")
        try:
            frappe.connect()
            frappe.set_user(self.body.get("user") or DEFAULT_USER)
            with self.transaction(frappe):
                yield frappe
        finally:
            frappe.destroy()

    @contextlib.contextmanager
    def data_site(self):
        """site(), with prints sent to stderr so stdout never mixes into data."""
        with contextlib.redirect_stdout(sys.stderr), self.site() as frappe:
            yield frappe

    @contextlib.contextmanager
    def transaction(self, frappe):
        try:
            yield
        except BaseException:
            # frappe.destroy() drops the message log, so keep it for describe().
            self.message_log = list(frappe.local.message_log)
            frappe.db.rollback()
            raise
        frappe.db.commit()

    @staticmethod
    def encode(reply: dict) -> bytes:
        line = json.dumps(reply, separators=(",", ":"), default=json_default())
        return (line + "\n").encode()


def json_default():
    """Frappe's JSON handler once Frappe is loaded, else str."""
    if "frappe" not in sys.modules:
        return str
    return importlib.import_module("frappe.utils.response").json_handler


def take_reply_fd(expected_inode: str) -> int | None:
    """Move fd 3 out of the way when it is weg's pipe; never touch it otherwise."""
    try:
        status = os.fstat(REPLY_FD)
    except OSError:
        return None
    if not stat.S_ISFIFO(status.st_mode) or str(status.st_ino) != expected_inode:
        return None
    reply_fd = os.dup(REPLY_FD)
    os.close(REPLY_FD)
    return reply_fd


def read_request() -> dict:
    """Read the whole request from stdin, then leave /dev/null on fd 0."""
    body = sys.stdin.buffer.read()
    null_fd = os.open(os.devnull, os.O_RDONLY)
    os.dup2(null_fd, 0)
    os.close(null_fd)
    return json.loads(body or b"{}")


def probe(request: Request) -> dict:
    return {"channel": request.channel.name, "python": platform.python_version()}


def evaluate(request: Request) -> None:
    code = compile(
        request.args["code"], request.args.get("filename") or DEFAULT_FILENAME, "exec"
    )
    with request.site() as frappe:
        exec(code, {"__name__": "__main__", "frappe": frappe})


def get_document(request: Request) -> dict:
    with request.data_site() as frappe:
        document = frappe.get_doc(request.args["doctype"], request.args["name"])
        document.check_permission("read")
        return document.as_dict()


def list_documents(request: Request) -> list:
    args = request.args
    with request.data_site() as frappe:
        return frappe.get_list(
            args["doctype"],
            filters=args.get("filters") or None,
            fields=args.get("fields") or ["name"],
            limit_page_length=args.get("limit") or 0,
            order_by=args.get("order_by") or None,
        )


def insert_document(request: Request) -> dict:
    fields = {**(request.args.get("doc") or {}), "doctype": request.args["doctype"]}
    with request.data_site() as frappe:
        return frappe.get_doc(fields).insert().as_dict()


def update_document(request: Request) -> dict:
    """Apply the patch and save; a stale modified in it fails the save."""
    with request.data_site() as frappe:
        document = frappe.get_doc(request.args["doctype"], request.args["name"])
        document.update(request.args.get("patch") or {})
        document.save()
        return document.as_dict()


def delete_document(request: Request) -> dict:
    doctype, name = request.args["doctype"], request.args["name"]
    with request.data_site() as frappe:
        frappe.delete_doc(doctype, name)
    return {"doctype": doctype, "name": name, "deleted": True}


def call_method(request: Request) -> object:
    with request.data_site() as frappe:
        method = whitelisted_method(frappe, request.args["method"])
        return frappe.call(method, **(request.args.get("kwargs") or {}))


def whitelisted_method(frappe, path: str):
    """Resolve path as frappe.handler.execute_cmd does, refusing a method
    that is not whitelisted."""
    overrides = frappe.get_hooks("override_whitelisted_methods", {}) or {}
    method = frappe.get_attr((overrides.get(path) or [path])[-1])
    frappe.is_whitelisted(method)
    return method


def run_query(request: Request) -> dict:
    query = SqlQuery(request.args["sql"], write=bool(request.args.get("write")))
    query.check()
    with request.data_site() as frappe, query.transaction(frappe):
        return query.execute(frappe)


class SqlQuery:
    """One SQL statement, run in a read-only transaction unless write is set."""

    def __init__(self, sql: str, *, write: bool) -> None:
        self.sql = sql
        self.write = write

    def check(self) -> None:
        if self.write or is_read_only(self.sql):
            return
        raise WegReadOnlyError("not a read-only query; pass --write to run it")

    def transaction(self, frappe):
        if self.write:
            return contextlib.nullcontext()
        return read_only_transaction(frappe)

    def execute(self, frappe) -> dict:
        try:
            rows = frappe.db.sql(self.sql, as_dict=False)
        except Exception as error:
            if error.args[:1] != (ER_READ_ONLY_TRANSACTION,):
                raise
            raise WegReadOnlyError(
                "the query writes in a read-only transaction; pass --write to run it"
            ) from error
        description = frappe.db._cursor.description or []
        return {
            "columns": [column[0] for column in description],
            "rows": [list(row) for row in rows],
        }


@contextlib.contextmanager
def read_only_transaction(frappe):
    """A READ ONLY transaction that is always rolled back."""
    frappe.db.rollback()
    frappe.db.begin(read_only=True)
    try:
        yield
    finally:
        frappe.db.rollback()


def is_read_only(sql: str) -> bool:
    """Whether sql is one statement that starts with a reading keyword.

    It guards against accidents, not against a hostile query: the read-only
    transaction stops a data change this lets through.
    """
    statement = SQL_TOKEN.sub(blank_sql_token, sql).lower().lstrip("( \t\r\n")
    first_word = FIRST_WORD.match(statement)
    _, _, after_first = statement.partition(";")
    return (
        first_word is not None
        and first_word[0] in READ_ONLY_KEYWORDS
        and not after_first.strip()
        and "/*" not in statement
        and not INTO_FILE.search(statement)
    )


def blank_sql_token(match: re.Match) -> str:
    """A quoted token becomes an empty literal, a comment a space."""
    return "''" if match[0][0] in QUOTES else " "


def reject_verb(request: Request) -> NoReturn:
    raise WegUsageError(f"unknown verb: {request.verb!r}")


VERBS = {
    "probe": probe,
    "eval": evaluate,
    "get": get_document,
    "list": list_documents,
    "insert": insert_document,
    "update": update_document,
    "delete": delete_document,
    "call": call_method,
    "query": run_query,
}


def run_bench_helper(launch: list) -> int:
    """Run frappe.utils.bench_helper as __main__ with args, from sites_dir."""
    sites_dir, *args = launch
    os.chdir(sites_dir)
    sys.argv[1:] = args
    runpy.run_module("frappe.utils.bench_helper", run_name="__main__", alter_sys=True)
    return 0


def exec_program(launch: dict) -> NoReturn:
    """Replace this process with launch["argv"], started in launch["cwd"]."""
    argv = launch["argv"]
    os.chdir(launch["cwd"])
    try:
        os.execvp(argv[0], argv)
    except OSError as error:
        print(f"weg: {argv[0]}: {error.strerror}", file=sys.stderr)
        sys.exit(EXIT_EXEC_FAILED)


def serve_request() -> int:
    channel = ReplyChannel.claim()
    return Request(read_request(), channel).answer()


LAUNCH_MODES = {
    FRAPPE_ARGV_ENV: run_bench_helper,
    EXEC_ARGV_ENV: exec_program,
}


def main() -> int:
    for variable, launch in LAUNCH_MODES.items():
        if variable in os.environ:
            return launch(json.loads(os.environ.pop(variable)))
    return serve_request()


if __name__ == "__main__":
    sys.exit(main())
