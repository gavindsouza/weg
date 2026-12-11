---
status: accepted
date: 2026-12-07
decision-makers: repository owner
---

# The local helper's reply channel: fd 3, with a reply file chosen at startup

Source: rebuild proposal, phase 0, where it was record 0005.

## Context and Problem Statement

The design runs an embedded `weg_helper.py` inside the bench environment and returns its reply on file descriptor 3, so stdout and stderr stay free for Frappe's own output. Any wrapper between weg and the bench Python that closes inherited descriptors would break that. weg reaches the bench Python through `devbox run`, `uv run`, or the venv interpreter directly.

Today's runner passes `[sitesDir, args...]` as JSON in the `WEG_FRAPPE_ARGV` environment variable and starts `python -c <runpy shim>` through `devbox run -c <bench> --`. `devbox run` double-quotes each argument and evaluates the result unquoted, so `$`, backticks, globs and repeated spaces would be mangled; the environment passes through untouched. It also ignores the working directory, so the shim changes into `sites/` itself.

Tested on 2026-12-03 on Linux with devbox 0.22.0, uv 0.13.9 and Frappe v15.128.0 (Python 3.11) with a real site. The parent is a short Go program that creates a pipe, passes its write end in `cmd.ExtraFiles`, closes its own copy after `Start` and reads the read end.

## Decision Outcome

Accepted for Linux. macOS is open.

1. **Launch.** The helper runs as `<bench>/env/bin/python <script path>`, behind `devbox run -c <bench> --` when the bench has a `devbox.json`. Launch data goes in a `WEG_FRAPPE_ARGV`-style environment variable and the change into `sites/` is done in Python; the request goes on stdin. Both survive devbox. The helper calls `frappe.init` and `frappe.connect` itself. `bench execute` is not a route for the helper: it resolves only attributes of installed apps.
2. **Channel chosen at helper startup.** Before importing Frappe or opening anything, the helper checks fd 3: `os.fstat(3)` must be a FIFO whose inode matches the one weg passes in the environment. It then duplicates the descriptor to a high number and closes 3. If the check fails, it writes its reply to `WEG_REPLY_FILE` instead. A late write cannot be trusted to fail with EBADF: if fd 3 had been closed, Python and Frappe would reuse the number for their own files and sockets.
3. **Reply file on every call.** weg creates a 0600 temporary file, passes its path as `WEG_REPLY_FILE` on every local call, and removes it afterwards. weg never reruns a helper call to recover a lost reply: helper calls can write to the database. A call that exits with no reply on either channel is a failure, reported with stderr attached.
4. **Framing.** The helper writes exactly one newline-terminated JSON line and closes the descriptor; it tolerates a broken pipe. weg reads fd 3 in a goroutine until the first newline. Process exit, not a fixed deadline, ends the wait, because helper operations can legitimately run for minutes. `cmd.WaitDelay` is set (or the child gets `*os.File` streams) so a grandchild holding stdout or stderr cannot hang `Wait`.
5. **Children.** Anything the helper spawns uses `close_fds=True` (Python's default), never `pass_fds` containing the reply descriptor.
6. **stderr is a log only.** weg parses nothing from it: devbox prints `Info:` lines and init-hook output there, and `uv run` can print interpreter and venv messages.
7. **Regression guard.** A probe test runs the fd 3 check through each wrapper in the phase 9 real-Frappe job on v15 and v16, with devbox and uv installed. A missing wrapper fails the job instead of skipping. A macOS runner job runs the same probe.

### Consequences

- The design's "temp-file fallback if phase 0 finds fd 3 lost" becomes: fd 3 verified on Linux; the reply file is a fallback the helper chooses at startup, never a rerun.
- The phase 0 item for fd 3 is closed for Linux and stays open for macOS.
- Develop's `close_inherited_fds` marks descriptors above 2 non-inheritable before the server runner's restart exec. It is not on the helper's path today; if weg ever routes helper calls through that runner, the startup check sends the reply to the file.

## More Information

### Evidence

#### Through devbox, uv and a venv interpreter

```
$ ./fd3parent python3 probe.py
fd3="{\"ok\":true,...}"  stdout=""  stderr=""
$ ./fd3parent devbox run -c <proj> -- <python3> -c 'import os;os.write(3,b"{\"ok\":1}")'
fd3="{\"ok\":1}"  stdout=""  stderr="Info: Running script ..."
$ ./fd3parent devbox run -c <proj> -- ls -l /proc/self/fd
0 -> /dev/null   1 -> pipe   2 -> pipe   3 -> pipe:[...]
$ ./fd3parent venv/bin/python probe.py                                    -> fd3 ok
$ ./fd3parent uv run --no-project --python venv/bin/python python probe.py -> fd3 ok
$ ./fd3parent uv run python probe.py    (project)  -> fd3 ok, stderr "Using CPython 3.13.5\nCreating virtual environment at: .venv\n"
stdin {"a":1} through direct python, uv run and devbox run -> fd3="{\"stdin_len\":7}" in each
```

A devbox project with packages and an init hook gave the same fd 3 result, with the hook's output on stderr.

#### Real Frappe v15

```
A $ fd3parent env/bin/python -m frappe.utils.bench_helper frappe --site <site> execute frappe.weg_probe.run
  fd3="{\"ok\": true, \"doctypes\": 275, ...}"  stdout=""  stderr=""
B   the WEG_FRAPPE_ARGV runpy shim, without devbox    -> same fd3, stdout "", stderr ""
C $ fd3parent bench --site <site> execute frappe.weg_probe.run   -> same fd3
```

The probe read the database before writing to fd 3. It had to be placed inside the frappe package, because `execute` resolves only installed apps; these runs show fd 3 is not closed on Frappe's path, while the helper's own route is A's interpreter with `-c`.

Source, v15 and develop: no `closerange`, `close_fds`, `os.close` or `dup2` on the `bench_helper` path. Develop's `frappe/runner.py` `close_inherited_fds` runs only before the server's restart exec.

#### A grandchild holding the pipe

```
subprocess.Popen(["sleep","4"], pass_fds=(3,)); write; close(3)  -> parent blocked 4.02 s
subprocess.Popen(["sleep","4"], close_fds=True); write; close(3)  -> 0.022 s
```

The grandchild's stdout and stderr were not redirected, so the 4 s block shows that an inherited pipe was held, not that fd 3 alone caused it. The parent read fd 3 to EOF before `Wait`, which is why the framing reads to the first newline and sets `WaitDelay`.

### Phase 9 outcome

Phase 9 built the helper and ran this decision against real Frappe on 2026-12-07.

- **A script path, not `-c`.** `devbox run` rewrites its arguments, so `-c <source>` would be mangled. weg writes the embedded helper to `<user cache dir>/weg/helper/<hash>/weg_helper.py` and runs that path. The file is alone in its directory because Python puts a script's directory on `sys.path`.
- **Request and arguments.** The request is JSON on standard input. The `bench` and `exec` modes take their argv from `WEG_FRAPPE_ARGV` and `WEG_EXEC_ARGV`, as JSON in the environment, which devbox leaves untouched. No Python source is built from strings anywhere in weg.
- **Verified on v15 and v16.** The startup FIFO and inode check and the reply file run in the helper's pytest suite (89 passed on each, 7 of them against the real framework) and in the probe, which runs the same channel check through each wrapper:

| Wrapper | Reply channel |
| --- | --- |
| none | fd 3 |
| `uv run` (uv 0.13.13) | fd 3 |
| a wrapper that closes fd 3 | reply file |
| a wrapper that points fd 3 at /dev/null | reply file |
| `devbox run` (host throwaway bench) | fd 3; a closing wrapper behind it gives the reply file |

  Frappe 15.130.0 ran on Python 3.11.18 and 16.63.1 on Python 3.14.10.
- **devbox ran on the host, not in the container.** The Frappe image has no devbox, and installing Nix inside it would test a different thing. The probe ran on a throwaway bench in a temporary directory whose interpreter has the same Python version, with `devbox run -c <bench> --`. No bench of the owner was touched.
- **A missing wrapper fails the run.** `TestProbeLive` runs only when `WEG_LIVE_PROBE_BENCH` is set and fails, never skips, when its wrapper is missing.

### Not verified

- macOS: fd 3 through devbox, uv and the venv interpreter, and Darwin's handling of guarded descriptors. Cheapest check: the same probe on a macOS runner.
- devbox with a full Frappe package set and process-compose.
- uv-managed benches built from a lockfile.
