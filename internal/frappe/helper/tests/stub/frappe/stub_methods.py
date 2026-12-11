"""Methods the call verb resolves by dotted path."""

import frappe


@frappe.whitelist
def ping() -> str:
    print("pinging")
    return "pong"


@frappe.whitelist
def echo(**kwargs) -> dict:
    return kwargs


@frappe.whitelist
def fail() -> None:
    raise frappe.DoesNotExistError("nothing here")


def internal() -> str:
    return "never"
