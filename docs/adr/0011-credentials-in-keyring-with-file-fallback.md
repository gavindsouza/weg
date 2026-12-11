---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Credentials in the keyring with a file fallback

Source: rebuild proposal, decision 10.

## Context and Problem Statement

Remote site API keys are secrets, and weg runs both on desktops and on headless machines where no keyring or prompt exists.

## Decision Outcome

Chosen option: store credentials in the OS keyring when one is available, in a 0600 file otherwise, with environment variables taking precedence over both. weg never prompts on a headless machine and never calls the keyring there. Only `creds` may import go-keyring.

### Consequences

* Good, because desktop users get OS-level protection and CI keeps working with variables.
* Bad, because two stores need tests, and a file fallback is weaker than the keyring.
