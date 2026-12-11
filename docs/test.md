# Testing

`weg test` runs an app's tests with Frappe's own test runner in the app's bench.

```bash
weg test
weg test --module my_app.tests.test_api --failfast
weg test --app my_app --doctype ToDo --test test_insert
weg test --coverage
weg test -- --skip-before-tests
```

| Flag | Meaning |
|---|---|
| `--app NAME` | the app to test; default the project's app, or the `apps/<name>` holding the current directory |
| `--site NAME` | the site to run on |
| `--module M` | only the tests of this Python module |
| `--doctype D` | only the tests of this DocType |
| `--test T` | only this test; repeatable |
| `--failfast` | stop at the first failure |
| `--coverage` | measure the app's code coverage |
| `--frappe 15,16` | run against each listed Frappe version, see below |
| `--rm` | remove the benches `--frappe` built, once their run ends |
| `--json`, `--jq` | the outcome on stdout |

Arguments after `--` go to `run-tests` unchanged.

## Output and exit code

The test output goes to stderr. weg exits with the test run's own status, so a failing test fails weg; Ctrl-C exits 130. weg sets `CI=1` for the run, because Frappe 15's `run-tests` exits 0 after failed tests without it. Stdout stays empty unless `--json` asks for `{"app", "site", "frappe", "exit_code", "passed"}`.

## Site and services

The site is `--site`, `WEG_SITE`, the project's default site, or the only site. A site whose `site_config.json` lacks `allow_tests` gets `allow_tests = 1`, and weg says so on stderr.

When the bench's services are not running, `test` starts MariaDB and Redis for the run and stops them afterwards, whatever the outcome. Services that already run are left as they are.

## Testing against 15 and 16

`weg test --frappe 15,16` runs the suite once per version, in the order given. Each version gets its own bench in `.weg/test/<major>/`: frappe on that version's branch, the app linked from your code, and every other app the default site installs. The bench is built the way `weg sync` builds one, with its plan on stderr. It is kept and reused, so a rerun only does what changed; `--rm` removes it after its run. Its MariaDB and Redis stop when the run ends, and its web server never starts, so it cannot clash with your own bench. `.weg/test/` stays out of git.

A failed version does not stop the next unless `--failfast`. A summary line per version goes to stderr, and weg exits with the first failed run's status. Under `--json` stdout carries one object per version: `{"frappe", "bench", "exit_code", "passed"}`. An unsupported or repeated version exits 2. The decision is recorded in [ADR 0026](adr/0026-test-against-several-frappe-versions-in-kept-benches.md).

```sh
weg test --frappe 15,16
weg test --frappe 15,16 --rm --json
```

The first run builds a bench per version; later runs reuse them. The exit code is the first failed version's own status, 0 when every version passed, 130 on Ctrl-C and 2 for an unsupported or repeated version. A suite that fails on one version and passes on the other points at code that needs a change for that Frappe version, and the failing version's output on stderr says where.
