"""The data verbs against the stub frappe: what they ask Frappe for, what
they reply, and that nothing Frappe prints reaches stdout."""

import json

import pytest

SITE = {"sites_dir": ".", "site": "a.localhost"}


def verb_request(verb: str, **args) -> dict:
    return {**SITE, "verb": verb, "args": args}


def frappe_calls(run) -> list:
    """The stub events between connect and the transaction's end."""
    return [
        event
        for event in run.events
        if event["event"] not in ("init", "connect", "set_user", "destroy")
    ]


def test_get_reads_with_permission(helper):
    run = helper(verb_request("get", doctype="ToDo", name="t1"))

    assert run.status == 0
    assert run.reply["data"] == {
        "doctype": "ToDo",
        "name": "t1",
        "modified": "2026-01-01 00:00:00",
    }
    assert frappe_calls(run) == [
        {"event": "get_doc", "doctype": "ToDo", "name": "t1"},
        {"event": "check_permission", "permission_type": "read"},
        {"event": "commit"},
    ]


def test_list_passes_the_query(helper):
    run = helper(
        verb_request(
            "list",
            doctype="ToDo",
            filters={"status": "Open"},
            fields=["name", "status"],
            limit=5,
            order_by="modified desc",
        )
    )

    assert run.reply["data"] == [{"name": "a"}, {"name": "b"}]
    assert frappe_calls(run)[0] == {
        "event": "get_list",
        "doctype": "ToDo",
        "filters": {"status": "Open"},
        "fields": ["name", "status"],
        "limit_page_length": 5,
        "order_by": "modified desc",
    }


def test_list_defaults_to_names_without_a_limit(helper):
    bare = helper(verb_request("list", doctype="ToDo"))

    assert frappe_calls(bare)[0] == {
        "event": "get_list",
        "doctype": "ToDo",
        "filters": None,
        "fields": ["name"],
        "limit_page_length": 0,
        "order_by": None,
    }


def test_insert_sets_the_doctype_and_commits(helper):
    run = helper(
        verb_request(
            "insert", doctype="ToDo", doc={"description": "x", "doctype": "No"}
        )
    )

    assert run.reply["data"] == {"description": "x", "doctype": "ToDo", "name": "new-1"}
    assert [event["event"] for event in frappe_calls(run)] == [
        "get_doc",
        "insert",
        "commit",
    ]


def test_update_keeps_modified_in_the_patch(helper):
    patch = {"description": "y", "modified": "2025-01-01 00:00:00"}

    run = helper(verb_request("update", doctype="ToDo", name="t1", patch=patch))

    assert run.reply["data"]["description"] == "y"
    assert run.reply["data"]["modified"] == "2025-01-01 00:00:00"
    assert [event["event"] for event in frappe_calls(run)] == [
        "get_doc",
        "update",
        "save",
        "commit",
    ]
    assert frappe_calls(run)[1]["patch"] == patch


def test_delete_replies_with_what_it_deleted(helper):
    run = helper(verb_request("delete", doctype="ToDo", name="t1"))

    assert run.reply["data"] == {"doctype": "ToDo", "name": "t1", "deleted": True}
    assert frappe_calls(run) == [
        {"event": "delete_doc", "doctype": "ToDo", "name": "t1"},
        {"event": "commit"},
    ]


@pytest.mark.parametrize(
    "request_body",
    [
        verb_request("get", doctype="ToDo", name="t1"),
        verb_request("list", doctype="ToDo"),
        verb_request("insert", doctype="ToDo", doc={}),
        verb_request("update", doctype="ToDo", name="t1", patch={}),
        verb_request("delete", doctype="ToDo", name="t1"),
        verb_request("call", method="frappe.stub_methods.ping"),
    ],
    ids=lambda body: body["verb"],
)
def test_prints_go_to_stderr_and_stdout_stays_empty(helper, request_body):
    run = helper(request_body)

    assert run.reply["ok"] is True
    assert run.stdout == ""
    assert run.stderr != ""


def test_a_missing_document_keeps_its_type_and_rolls_back(helper):
    run = helper(verb_request("get", doctype="ToDo", name="missing"))

    assert run.status == 1
    assert run.reply["error"]["type"] == "DoesNotExistError"
    assert run.reply["error"]["message"] == "ToDo missing not found"
    assert "rollback" in run.event_names
    assert "commit" not in run.event_names
    assert run.stdout == ""


def test_call_runs_a_whitelisted_method_with_kwargs(helper):
    run = helper(
        verb_request("call", method="frappe.stub_methods.echo", kwargs={"a": [1, 2]})
    )

    assert run.reply["data"] == {"a": [1, 2]}
    assert frappe_calls(run) == [
        {"event": "get_attr", "path": "frappe.stub_methods.echo"},
        {"event": "call", "method": "echo", "kwargs": {"a": [1, 2]}},
        {"event": "commit"},
    ]


def test_call_refuses_a_method_that_is_not_whitelisted(helper):
    run = helper(verb_request("call", method="frappe.stub_methods.internal"))

    assert run.reply["error"]["type"] == "PermissionError"
    assert "call" not in run.event_names
    assert "commit" not in run.event_names


def test_call_follows_the_last_override(helper):
    hooks = {
        "override_whitelisted_methods": {
            "frappe.stub_methods.internal": [
                "frappe.stub_methods.echo",
                "frappe.stub_methods.ping",
            ]
        }
    }

    run = helper(
        verb_request("call", method="frappe.stub_methods.internal"),
        env={"WEG_STUB_HOOKS": json.dumps(hooks)},
    )

    assert run.reply["data"] == "pong"
    assert frappe_calls(run)[0] == {
        "event": "get_attr",
        "path": "frappe.stub_methods.ping",
    }


def test_a_failing_method_keeps_its_type(helper):
    run = helper(verb_request("call", method="frappe.stub_methods.fail"))

    assert run.reply["error"]["type"] == "DoesNotExistError"
    assert run.reply["error"]["message"] == "nothing here"
    assert "commit" not in run.event_names


def test_a_read_query_runs_in_a_read_only_transaction(helper):
    run = helper(verb_request("query", sql="select name, idx from tabToDo"))

    assert run.reply["data"] == {
        "columns": ["name", "idx"],
        "rows": [["a", 1], ["b", 2]],
    }
    assert frappe_calls(run) == [
        {"event": "rollback"},
        {"event": "begin", "read_only": True},
        {"event": "sql", "query": "select name, idx from tabToDo", "as_dict": False},
        {"event": "rollback"},
        {"event": "commit"},
    ]


def test_a_write_query_is_refused_before_connecting(helper):
    run = helper(verb_request("query", sql="update tabToDo set status = 'Closed'"))

    assert run.status == 1
    assert run.reply["error"]["type"] == "WegReadOnlyError"
    assert run.reply["error"]["message"].endswith("pass --write to run it")
    assert run.events == []


def test_a_write_query_runs_and_commits_with_write(helper):
    sql = "update tabToDo set status = 'Closed'"

    run = helper(verb_request("query", sql=sql, write=True))

    assert run.reply["ok"] is True
    assert frappe_calls(run) == [
        {"event": "sql", "query": sql, "as_dict": False},
        {"event": "commit"},
    ]


def test_a_write_inside_the_read_only_transaction_is_a_read_only_error(helper):
    run = helper(
        verb_request(
            "query", sql="with x as (select 1) select * from read_only_violation"
        )
    )

    assert run.reply["error"]["type"] == "WegReadOnlyError"
    assert "commit" not in run.event_names
    assert run.event_names.count("rollback") >= 2
