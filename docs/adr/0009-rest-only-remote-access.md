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
