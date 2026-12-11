---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# REST only for remote access

Source: rebuild proposal, decision 1.

## Context and Problem Statement

Pulling and pushing documents from a remote site could use a helper app installed on the site, or the site's own REST API.

## Decision Outcome

Chosen option: no server-side helper app. The remote engine talks to the site over REST behind a client interface in `remote/site`, the only package that may use `net/http` for it.

### Consequences

* Good, because a site needs nothing installed to be pulled from.
* Bad, because every operation is limited to what the REST API exposes.

## More Information

### Phase 9: the REST v2 endpoints

Checked on 2026-12-07 against throwaway sites in the phase 9 real-Frappe job: on Frappe 15.130.0 and on 16.63.1, `GET /api/v2/document/ToDo?limit=1` and `GET /api/v2/doctype/ToDo/meta` both answered 200. The shell-access commands use `/api/resource` and `/api/method`, which both versions serve, and do not depend on v2. The same decision covers them: `weg doc` and `weg call` reach a remote site only over REST through `remote/site` (see [0024](0024-shell-access-on-the-rebuilt-tree.md)).
