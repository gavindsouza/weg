"""Spawns weg_helper.py the way weg does: request on stdin, reply on fd 3.

Each run starts `sys.executable weg_helper.py` through a small `bash` wrapper
that places the descriptor under test on fd 3, and returns what arrived on
fd 3, in the reply file, on stdout and on stderr. The wrapper is bash, not
sh: the pipe's write end sits at fd 10 or above, and a POSIX sh such as
dash, Debian's sh, accepts only single-digit descriptors in a redirection.
"""

import fcntl
import json
import os
import subprocess
import sys
import threading
from dataclasses import dataclass, field
from pathlib import Path

import pytest

HELPER = Path(__file__).resolve().parent.parent / "weg_helper.py"
STUB = Path(__file__).resolve().parent / "stub"
LIVE_ENV = ("WEG_HELPER_LIVE_SITES_DIR", "WEG_HELPER_LIVE_SITE")
HIGH_FD = 10
TIMEOUT = 30


@dataclass
class HelperRun:
    """What one helper run left behind."""

    fd3: bytes
    reply_file: bytes
    stdout: str
    stderr: str
    status: int
    events: list = field(default_factory=list)

    @property
    def reply(self) -> dict:
        return json.loads(self.fd3 or self.reply_file)

    @property
    def event_names(self) -> list:
        return [event["event"] for event in self.events]


@dataclass
class Fd3:
    """The descriptor a run puts on the helper's fd 3, and the inode it announces."""

    redirect: str
    inode: str
    write_fd: int | None = None
    read_fd: int | None = None

    @classmethod
    def pipe(cls) -> "Fd3":
        read_fd, write_fd = make_pipe()
        return cls(
            f"3>&{write_fd} {write_fd}>&-",
            pipe_inode(write_fd),
            write_fd,
            read_fd,
        )

    @classmethod
    def wrong_fifo(cls) -> "Fd3":
        """weg's kind of pipe on fd 3, but not the one the inode names."""
        fd3 = cls.pipe()
        fd3.inode = unused_pipe_inode()
        return fd3

    @classmethod
    def closed(cls) -> "Fd3":
        return cls("3>&-", unused_pipe_inode())

    @classmethod
    def devnull(cls) -> "Fd3":
        return cls("3>/dev/null", str(os.stat(os.devnull).st_ino))

    @property
    def pass_fds(self) -> tuple:
        return () if self.write_fd is None else (self.write_fd,)


KINDS = {
    "pipe": Fd3.pipe,
    "wrong-fifo": Fd3.wrong_fifo,
    "closed": Fd3.closed,
    "devnull": Fd3.devnull,
}


class HelperSpawner:
    """Runs the helper in a temp dir with the stub frappe on PYTHONPATH."""

    def __init__(self, tmp_path: Path) -> None:
        self.tmp_path = tmp_path
        self.stub_log = tmp_path / "stub-log.jsonl"
        self.reply_path = tmp_path / "reply.json"

    def __call__(
        self,
        request: dict | None = None,
        *,
        fd3: str = "pipe",
        reply_file: bytes | None = b"",
        frappe: bool = True,
        env: dict | None = None,
    ) -> HelperRun:
        """Run once; reply_file=None passes no WEG_REPLY_FILE."""
        descriptor = KINDS[fd3]()
        reader = PipeReader(descriptor.read_fd)
        process = subprocess.Popen(
            [
                "bash",
                "-c",
                f'exec "$@" {descriptor.redirect}',
                "bash",
                sys.executable,
                str(HELPER),
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            pass_fds=descriptor.pass_fds,
            cwd=self.tmp_path,
            env=self.environment(descriptor, reply_file, frappe) | (env or {}),
        )
        close_quietly(descriptor.write_fd)
        body = b"" if request is None else json.dumps(request).encode()
        stdout, stderr = process.communicate(body, timeout=TIMEOUT)
        return HelperRun(
            fd3=reader.result(),
            reply_file=self.reply_path.read_bytes() if reply_file is not None else b"",
            stdout=stdout.decode(),
            stderr=stderr.decode(),
            status=process.returncode,
            events=self.events(),
        )

    def environment(
        self, descriptor: Fd3, reply_file: bytes | None, frappe: bool
    ) -> dict:
        env = {
            "PATH": os.environ["PATH"],
            "HOME": str(self.tmp_path),
            "PYTHONDONTWRITEBYTECODE": "1",
            "WEG_STUB_LOG": str(self.stub_log),
            "WEG_REPLY_FD_INO": descriptor.inode,
        }
        if frappe:
            env["PYTHONPATH"] = str(STUB)
        if reply_file is not None:
            self.create_reply_file(reply_file)
            env["WEG_REPLY_FILE"] = str(self.reply_path)
        return env

    def create_reply_file(self, content: bytes) -> None:
        """Create the 0600 reply file weg would, holding content."""
        fd = os.open(self.reply_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "wb") as reply:
            reply.write(content)

    def events(self) -> list:
        if not self.stub_log.exists():
            return []
        return [json.loads(line) for line in self.stub_log.read_text().splitlines()]


class PipeReader:
    """Drains a pipe's read end in a thread, so a large reply cannot block."""

    def __init__(self, fd: int | None) -> None:
        self.fd = fd
        self.chunks: list = []
        self.thread = threading.Thread(target=self.drain, daemon=True)
        self.thread.start()

    def drain(self) -> None:
        if self.fd is None:
            return
        with os.fdopen(self.fd, "rb") as pipe:
            self.chunks.extend(iter(lambda: pipe.read(65536), b""))

    def result(self) -> bytes:
        self.thread.join(TIMEOUT)
        return b"".join(self.chunks)


def make_pipe() -> tuple:
    """A pipe whose write end sits above fd 3, so the redirect cannot clobber it."""
    read_fd, write_fd = os.pipe()
    high_write_fd = fcntl.fcntl(write_fd, fcntl.F_DUPFD_CLOEXEC, HIGH_FD)
    os.close(write_fd)
    return read_fd, high_write_fd


def pipe_inode(fd: int) -> str:
    return str(os.fstat(fd).st_ino)


def unused_pipe_inode() -> str:
    read_fd, write_fd = os.pipe()
    inode = pipe_inode(write_fd)
    os.close(read_fd)
    os.close(write_fd)
    return inode


def close_quietly(fd: int | None) -> None:
    if fd is not None:
        os.close(fd)


@pytest.fixture
def helper(tmp_path: Path) -> HelperSpawner:
    return HelperSpawner(tmp_path)


def pytest_collection_modifyitems(config, items) -> None:
    """Skip the live tests unless a real site is named."""
    if all(os.environ.get(name) for name in LIVE_ENV):
        return
    skip_live = pytest.mark.skip(reason="needs " + " and ".join(LIVE_ENV))
    for item in items:
        if "live" in item.keywords:
            item.add_marker(skip_live)
