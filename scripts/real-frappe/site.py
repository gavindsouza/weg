"""Drives the disposable Frappe site that scripts/real-frappe.sh starts.

Runs inside the backend container with the bench's Python, against gunicorn
on localhost:8000, and prints one JSON value per call.

usage:
  site.py setup
  site.py insert <doctype> <json>
  site.py update <doctype> <name> <json>
  site.py get <doctype> <name>
  site.py exists <doctype> <name>
  site.py versions <doctype> <name>
  site.py delete <doctype> <name>
  site.py meta <doctype>...

setup logs in as Administrator and prints API tokens ("key:secret") for
Administrator and for dev@example.com. The other commands authenticate with
the token in WEG_TOKEN.
"""

import json
import os
import sys

import requests

BASE = "http://localhost:8000"
HEADERS = {"Host": "localhost", "Accept": "application/json"}
DEV = "dev@example.com"


def fail(response):
	sys.exit(f"{response.request.method} {response.url}: {response.status_code} {response.text[:600]}")


def checked(response):
	if not response.ok:
		fail(response)
	return response.json()


def token_session():
	session = requests.Session()
	session.headers.update(HEADERS)
	session.headers["Authorization"] = f"token {os.environ['WEG_TOKEN']}"
	return session


def generate_keys(session, user):
	reply = checked(session.post(f"{BASE}/api/method/frappe.core.doctype.user.user.generate_keys", data={"user": user}))
	secret = reply["message"]["api_secret"]
	key = reply["message"].get("api_key")
	if not key:
		key = checked(session.get(f"{BASE}/api/resource/User/{user}"))["data"]["api_key"]
	return f"{key}:{secret}"


def setup():
	session = requests.Session()
	session.headers.update(HEADERS)
	checked(session.post(f"{BASE}/api/method/login", data={"usr": "Administrator", "pwd": "admin"}))
	checked(session.post(f"{BASE}/api/resource/User", json={
		"email": DEV,
		"first_name": "Dana",
		"last_name": "Dev",
		"user_type": "System User",
		"send_welcome_email": 0,
		"roles": [{"role": "System Manager"}, {"role": "Script Manager"}],
	}))
	return {"admin": generate_keys(session, "Administrator"), "dev": generate_keys(session, DEV)}


def insert(doctype, fields):
	return checked(token_session().post(f"{BASE}/api/resource/{doctype}", json=json.loads(fields)))["data"]


def update(doctype, name, fields):
	return checked(token_session().put(f"{BASE}/api/resource/{doctype}/{name}", json=json.loads(fields)))["data"]


def get(doctype, name):
	return checked(token_session().get(f"{BASE}/api/resource/{doctype}/{name}"))["data"]


def exists(doctype, name):
	response = token_session().get(f"{BASE}/api/resource/{doctype}/{name}")
	if response.status_code == 404:
		return False
	checked(response)
	return True


def versions(doctype, name):
	filters = json.dumps({"ref_doctype": doctype, "docname": name})
	reply = checked(token_session().get(
		f"{BASE}/api/method/frappe.client.get_count", params={"doctype": "Version", "filters": filters}
	))
	return reply["message"]


def delete(doctype, name):
	return checked(token_session().delete(f"{BASE}/api/resource/{doctype}/{name}"))


def meta(*doctypes):
	"""The fields of each DocType as the live site declares them, as the
	fixture internal/remote/site/testdata/flow_fields.json lists them."""
	session = token_session()
	out = {}
	for doctype in doctypes:
		fields = checked(session.get(f"{BASE}/api/resource/DocType/{doctype}"))["data"]["fields"]
		out[doctype] = [{"fieldname": f["fieldname"], "fieldtype": f["fieldtype"]} for f in fields]
	return out


COMMANDS = {
	"setup": setup, "insert": insert, "update": update, "get": get, "exists": exists, "versions": versions,
	"delete": delete, "meta": meta,
}


def main():
	if len(sys.argv) < 2 or sys.argv[1] not in COMMANDS:
		sys.exit(__doc__)
	print(json.dumps(COMMANDS[sys.argv[1]](*sys.argv[2:]), default=str))


if __name__ == "__main__":
	main()
