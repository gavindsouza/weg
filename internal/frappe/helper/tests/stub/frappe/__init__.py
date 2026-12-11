"""The few frappe names the helper touches.

Each call appends one JSON line to the file named by WEG_STUB_LOG, so a test
can see the connect, commit, rollback and destroy order and every argument
the helper passed. The document and method calls print a line, as chatty
Frappe code does, so a test can see where prints go.

A document named "missing" does not exist, and WEG_STUB_HOOKS holds the
hooks as JSON.
"""

import importlib
import json
import os

MISSING = "missing"
MODIFIED = "2026-01-01 00:00:00"
# A query naming this table fails as MariaDB does inside a READ ONLY
# transaction.
READ_ONLY_VIOLATION = "read_only_violation"


class DoesNotExistError(Exception):
    pass


# Frappe shadows the builtin name too.
class PermissionError(Exception):
    pass


class OperationalError(Exception):
    """Stands in for the driver's error, which carries the MariaDB code first."""


class Local:
    """Request-scoped state, like frappe.local."""


class Cursor:
    description = None


class Database:
    def __init__(self) -> None:
        self._cursor = Cursor()

    def commit(self) -> None:
        record("commit")

    def rollback(self) -> None:
        record("rollback")

    def begin(self, *, read_only: bool = False) -> None:
        record("begin", read_only=read_only)

    def sql(self, query: str, as_dict: bool = False) -> tuple:
        record("sql", query=query, as_dict=as_dict)
        if READ_ONLY_VIOLATION in query:
            raise OperationalError(1792, "Cannot execute statement in a READ ONLY")
        self._cursor.description = (("name", 253), ("idx", 3))
        return (("a", 1), ("b", 2))


class Document:
    def __init__(self, fields: dict) -> None:
        self.fields = dict(fields)

    def check_permission(self, permission_type: str) -> None:
        record("check_permission", permission_type=permission_type)

    def update(self, patch: dict) -> None:
        record("update", patch=patch)
        self.fields.update(patch)

    def insert(self) -> "Document":
        print("inserting")
        record("insert", fields=self.fields)
        self.fields.setdefault("name", "new-1")
        return self

    def save(self) -> "Document":
        print("saving")
        record("save", fields=self.fields)
        return self

    def as_dict(self) -> dict:
        return dict(self.fields)


local = Local()
db = None
whitelisted = set()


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


def get_doc(*args) -> Document:
    if len(args) == 1:
        record("get_doc", fields=args[0])
        return Document(args[0])
    doctype, name = args
    record("get_doc", doctype=doctype, name=name)
    print("loading", doctype, name)
    if name == MISSING:
        raise DoesNotExistError(f"{doctype} {name} not found")
    return Document({"doctype": doctype, "name": name, "modified": MODIFIED})


def get_list(doctype: str, **kwargs) -> list:
    record("get_list", doctype=doctype, **kwargs)
    print("listing", doctype)
    return [{"name": "a"}, {"name": "b"}]


def delete_doc(doctype: str, name: str) -> None:
    record("delete_doc", doctype=doctype, name=name)
    print("deleting", doctype, name)


def get_hooks(hook: str, default=None):
    hooks = json.loads(os.environ.get("WEG_STUB_HOOKS") or "{}")
    return hooks.get(hook, default)


def get_attr(path: str):
    record("get_attr", path=path)
    module, _, name = path.rpartition(".")
    return getattr(importlib.import_module(module), name)


def whitelist(method):
    whitelisted.add(method)
    return method


def is_whitelisted(method) -> None:
    if method not in whitelisted:
        raise PermissionError(f"Function {method.__name__} is not whitelisted.")


def call(method, **kwargs):
    record("call", method=method.__name__, kwargs=kwargs)
    return method(**kwargs)
