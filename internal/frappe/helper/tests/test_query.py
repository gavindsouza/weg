"""is_read_only, the check a query passes before it runs without --write."""

import importlib.util

import pytest
from conftest import HELPER


def load_helper():
    spec = importlib.util.spec_from_file_location("weg_helper", HELPER)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


is_read_only = load_helper().is_read_only

READ_ONLY = [
    "select 1",
    "SELECT name FROM tabToDo",
    "  \n\tselect 1;  ",
    "(select 1) union (select 2)",
    "-- a comment\nselect 1",
    "/* a comment */ select 1",
    "# a comment\nselect 1",
    "show tables",
    "Describe tabToDo",
    "desc tabToDo",
    "explain select * from tabToDo",
    "with recent as (select name from tabToDo) select * from recent",
    "select ';' as semicolon",
    "select 'it''s; fine'",
    'select "--; drop table x"',
    "select * from \x60weird;name\x60",
    "select 'into outfile'",
    "select 1 -- trailing; comment",
]

WRITES = [
    "",
    "   ",
    "-- only a comment",
    "update tabToDo set status = 'Closed'",
    "UPDATE tabToDo SET status = 'Closed'",
    "drop table tabToDo",
    "delete from tabToDo",
    "insert into tabToDo (name) values ('x')",
    "select 1; drop table tabToDo",
    "select 1;\ndelete from tabToDo",
    "select 1 /* ; */ ; update tabToDo set x = 1",
    "/* select */ update tabToDo set x = 1",
    "-- select\nupdate tabToDo set x = 1",
    "select * from tabToDo into outfile '/tmp/x'",
    "SELECT * FROM tabToDo INTO\nDUMPFILE '/tmp/x'",
    "select 1 /*! ; drop table tabToDo */",
    "select 1 /*M! ; drop table tabToDo */",
    "select 1--1; drop table tabToDo",
    "selectx 1",
    "set autocommit = 1",
    "call some_procedure()",
]


@pytest.mark.parametrize("sql", READ_ONLY)
def test_read_only_statements_pass(sql):
    assert is_read_only(sql) is True


@pytest.mark.parametrize("sql", WRITES)
def test_other_statements_need_write(sql):
    assert is_read_only(sql) is False
