"""The verbs against a real Frappe site, named by WEG_HELPER_LIVE_SITES_DIR
and WEG_HELPER_LIVE_SITE. Each test cleans up the ToDo rows it makes."""

import os

import pytest

pytestmark = pytest.mark.live


@pytest.fixture
def site(helper):
    """Runs one verb on the live site and returns the helper run."""
    target = {
        "sites_dir": os.environ.get("WEG_HELPER_LIVE_SITES_DIR", ""),
        "site": os.environ.get("WEG_HELPER_LIVE_SITE", ""),
    }

    def run_verb(verb: str, **args):
        return helper({**target, "verb": verb, "args": args}, frappe=False)

    return run_verb


@pytest.fixture
def todo(site):
    """A ToDo for the test, deleted afterwards if it still exists."""
    name = site("insert", doctype="ToDo", doc={"description": "weg live"}).reply[
        "data"
    ]["name"]
    yield name
    site("delete", doctype="ToDo", name=name)


def data(run):
    assert run.reply["ok"] is True, run.reply
    assert run.stdout == ""
    return run.reply["data"]


def error_type(run) -> str:
    assert run.reply["ok"] is False
    return run.reply["error"]["type"]


def test_todo_round_trip(site):
    created = data(site("insert", doctype="ToDo", doc={"description": "weg trip"}))
    name = created["name"]

    assert data(site("get", doctype="ToDo", name=name))["description"] == "weg trip"

    patch = {"description": "weg changed", "modified": created["modified"]}
    updated = data(site("update", doctype="ToDo", name=name, patch=patch))
    assert updated["description"] == "weg changed"

    stale = {"description": "weg stale", "modified": created["modified"]}
    stale_run = site("update", doctype="ToDo", name=name, patch=stale)
    assert error_type(stale_run) == "TimestampMismatchError"

    listed = data(
        site(
            "list",
            doctype="ToDo",
            filters={"name": name},
            fields=["name", "description"],
        )
    )
    assert listed == [{"name": name, "description": "weg changed"}]

    assert data(site("delete", doctype="ToDo", name=name))["deleted"] is True
    gone = site("get", doctype="ToDo", name=name)
    assert error_type(gone) == "DoesNotExistError"


def test_call_ping(site):
    assert data(site("call", method="frappe.ping")) == "pong"


def test_call_refuses_a_method_that_is_not_whitelisted(site):
    assert error_type(site("call", method="frappe.utils.now")) == "PermissionError"


def test_query_returns_columns(site, todo):
    sql = f"select name, description from tabToDo where name = '{todo}'"

    rows = data(site("query", sql=sql))

    assert rows == {"columns": ["name", "description"], "rows": [[todo, "weg live"]]}


def test_query_refuses_a_write_without_write(site, todo):
    sql = f"update tabToDo set description = 'weg written' where name = '{todo}'"

    assert error_type(site("query", sql=sql)) == "WegReadOnlyError"
    unchanged = data(site("get", doctype="ToDo", name=todo))
    assert unchanged["description"] == "weg live"


def test_query_writes_with_write(site, todo):
    sql = f"update tabToDo set description = 'weg written' where name = '{todo}'"

    data(site("query", sql=sql, write=True))

    assert data(site("get", doctype="ToDo", name=todo))["description"] == "weg written"


def test_eval_prints_to_stdout(site):
    run = site("eval", code="print(frappe.local.site)")

    assert run.reply["ok"] is True
    assert run.stdout == os.environ["WEG_HELPER_LIVE_SITE"] + "\n"
