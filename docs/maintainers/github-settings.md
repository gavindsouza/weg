# GitHub settings for the weg repository

The repository's gates live in two places. The files in the tree (Makefile,
linter and architecture configs, `legacy.txt`, the xfail list, workflows,
hooks, CODEOWNERS) say what is checked. The GitHub settings below decide
whether a change can reach `main` without passing those checks. The
settings are not stored in the repository, so the owner applies them by
hand, from the web UI or with the `gh api` calls at the end of this page.

## Summary

| Setting | Value |
| --- | --- |
| Ruleset "main: checks" | No deletion, no force push, `check (linux)` and `gates` required and up to date, no bypass |
| Ruleset "main: code-owner review" | Pull request with 1 approval from a code owner, stale approvals dismissed; Repository admin bypasses always |
| Workflow token | Read-only by default; Actions may not create or approve pull requests |
| Dependency updates | Renovate app on this repository only; Dependabot version updates off, Dependabot alerts on |
| macOS job | Not a required check |
| Pages | Source GitHub Actions; `github-pages` environment deploys from `v*` tags |

## Why two rulesets

The owner lands work by fast-forwarding `main` to a reviewed pull request
branch. A single rule that requires code-owner review would block that
push, and GitHub does not let an author approve their own pull request, so
a sole code owner could never satisfy it. The two rulesets split the
concerns:

- **"main: checks"** binds everyone, the owner included. A fast-forward
  keeps the pull request's commit IDs, which already passed the checks, so
  it can land.
- **"main: code-owner review"** binds every account except the owner, who
  is on its bypass list. Any other account, automated ones included, needs
  the owner's review before a change to a file in `.github/CODEOWNERS`
  lands.

The trade-off: code-owner review never binds the owner's own pushes. What
binds them is the `gates` job, which runs `scripts/gate-compare.sh` against
the base branch and fails when a change removes a linter, loosens a
threshold, adds a legacy path or an expected failure, or adds a `nolint`
without a reason.

## Unverified: fast-forward under the checks ruleset

It is not yet confirmed that GitHub accepts a fast-forward push to `main`
under a ruleset that requires status checks with "up to date" enabled.
Confirm it on a scratch repository before relying on it:

1. Create a private scratch repository under the owner's account.
2. Add a workflow with two jobs named `check (linux)` and `gates` that each
   run `true`, triggered on `push` to `main` and on `pull_request`. Push it
   to `main`.
3. Apply ruleset 1 below to the scratch repository (change the repository
   name in the `gh api` call).
4. Push a branch with one new commit, open a pull request and wait for both
   checks to pass on it.
5. Run `git push origin <branch>:main`. Expected: accepted, and `main` now
   points at the branch's commit.
6. Commit something directly on a local `main` and push it. Expected:
   refused, because that commit has no passing checks.
7. Push a branch whose base is behind `main`, let its checks pass, and try
   to push it to `main`. Expected: refused as not a fast-forward.
8. Delete the scratch repository.

If step 5 is refused, the checks ruleset needs a different landing path
(for example merging the pull request with a merge method that keeps the
commits), and this page and the proposal's question 14 are updated before
the rulesets go on `main`.

## Ruleset 1: "main: checks"

Settings, Rules, Rulesets, New branch ruleset:

- Name `main: checks`, enforcement **Active**, bypass list **empty**.
- Target branches: **Include default branch**.
- Rules:
  - **Restrict deletions**.
  - **Block force pushes**.
  - **Require status checks to pass**, with **Require branches to be up to
    date before merging** on. Add `check (linux)` and `gates`, each with
    source **GitHub Actions**.

The macOS job, `build and test (macos, non-blocking)`, is deliberately not
added: it runs with `continue-on-error` and only reports.

## Ruleset 2: "main: code-owner review"

- Name `main: code-owner review`, enforcement **Active**.
- Bypass list: the **Repository admin** role, mode **Always**. This is the
  owner, so fast-forward landing still works.
- Target branches: **Include default branch**.
- Rules: **Require a pull request before merging**, with:
  - Required approvals: **1**.
  - **Require review from Code Owners**.
  - **Dismiss stale pull request approvals when new commits are pushed**.

## Actions settings

Settings, Actions, General:

- Workflow permissions: **Read repository contents and packages
  permissions**. Jobs that need more ask for it in the workflow file.
- **Allow GitHub Actions to create and approve pull requests**: off.

## Dependency updates

- Install the Renovate GitHub app from <https://github.com/apps/renovate>
  with **Only select repositories** and pick this repository only. It reads
  `renovate.json` from the default branch.
- Dependabot version updates are off: `.github/dependabot.yml` was removed
  when Renovate took over. Settings, Code security: keep **Dependabot
  alerts** on.

## Documentation site

`.github/workflows/pages.yml` builds the site on pull requests and deploys
it on a manual run or a `v*` tag, but only once Pages is enabled:

- Settings, Pages: set **Source** to **GitHub Actions**.
- Settings, Environments, `github-pages`: under **Deployment branches and
  tags**, add a tag rule for `v*` so a tag's run can deploy. A manual run
  from the default branch is allowed by default.

The site then lives at <https://weg.gavv.in/>: Settings, Pages has `weg.gavv.in` as the custom domain, and DNS has a CNAME from that name to `gavindsouza.github.io`.

## Loosening a gate on purpose

The gate comparison has no override in the tree. To land a change that
loosens a gate deliberately, the owner:

1. Edits ruleset "main: checks" and removes `gates` from the required
   checks, for that one landing only.
2. Lands the change. The `gates` job on the push to `main` compares with
   the previous `main` and fails once; that red run is expected.
3. Restores `gates` as a required check straight away.

The reason for the loosening goes in the commit message.

## The same settings through the API

These calls change repository settings. They are for the owner to run, once,
with an authenticated `gh`. Nothing in the repository's tooling runs them.

Ruleset 1, saved as `main-checks.json`. `integration_id` 15368 is the
GitHub Actions app, so only Actions can satisfy the checks.

```json
{
  "name": "main: checks",
  "target": "branch",
  "enforcement": "active",
  "bypass_actors": [],
  "conditions": {
    "ref_name": { "include": ["~DEFAULT_BRANCH"], "exclude": [] }
  },
  "rules": [
    { "type": "deletion" },
    { "type": "non_fast_forward" },
    {
      "type": "required_status_checks",
      "parameters": {
        "strict_required_status_checks_policy": true,
        "do_not_enforce_on_create": false,
        "required_status_checks": [
          { "context": "check (linux)", "integration_id": 15368 },
          { "context": "gates", "integration_id": 15368 }
        ]
      }
    }
  ]
}
```

Ruleset 2, saved as `main-code-owner-review.json`. `actor_id` 5 with
`RepositoryRole` is GitHub's built-in Repository admin role.

```json
{
  "name": "main: code-owner review",
  "target": "branch",
  "enforcement": "active",
  "bypass_actors": [
    { "actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always" }
  ],
  "conditions": {
    "ref_name": { "include": ["~DEFAULT_BRANCH"], "exclude": [] }
  },
  "rules": [
    {
      "type": "pull_request",
      "parameters": {
        "required_approving_review_count": 1,
        "require_code_owner_review": true,
        "dismiss_stale_reviews_on_push": true,
        "require_last_push_approval": false,
        "required_review_thread_resolution": false
      }
    }
  ]
}
```

Apply them and the Actions settings (owner only):

```sh
gh api -X POST repos/gavindsouza/weg/rulesets --input main-checks.json
gh api -X POST repos/gavindsouza/weg/rulesets --input main-code-owner-review.json
gh api -X PUT repos/gavindsouza/weg/actions/permissions/workflow \
  -f default_workflow_permissions=read -F can_approve_pull_request_reviews=false
```

Afterwards, `gh api repos/gavindsouza/weg/rulesets` lists both rulesets,
and the Rules page in the web UI should match the sections above. Renovate
and Dependabot alerts are set in the web UI.
