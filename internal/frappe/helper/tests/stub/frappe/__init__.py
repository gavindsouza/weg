"""The few frappe names the helper touches.

Each call appends one JSON line to the file named by WEG_STUB_LOG, so a test
can see the connect, commit, rollback and destroy order.
"""

import json
import os


class Local:
    """Request-scoped state, like frappe.local."""


class Database:
    def commit(self) -> None:
        record("commit")

    def rollback(self) -> None:
        record("rollback")


local = Local()
db = None


def record(event: str, **details) -> None:
    with open(os.environ["WEG_STUB_LOG"], "a") as log:
        log.write(json.dumps({"event": event, **details}) + "\n")


def init(site: str, sites_path: str = ".") -> None:
    local.site = site
    local.message_log = []
    record("init", site=site, sites_path=sites_path, cwd=os.getcwd())


def connect() -> None:
    global db
    db = Database()
    record("connect")


def set_user(user: str) -> None:
    local.user = user
    record("set_user", user=user)


def destroy() -> None:
    global db
    db = None
    local.__dict__.clear()
    record("destroy")
