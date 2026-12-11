---
status: accepted
date: 2026-12-12
decision-makers: repository owner
---

# Build the docs site with Material for MkDocs

## Context and Problem Statement

The pages under `docs/` are written to be read on GitHub. A release needs them as a site with navigation and search, and a broken link between pages should fail the check before it reaches a reader. Which generator builds the site, how is it checked, and when is it published?

## Decision Drivers

* Every tool comes pinned through the flake; nothing is installed outside Nix and no Node toolchain joins the dev shell.
* The pages stay plain Markdown that reads the same on GitHub, so links and heading anchors must resolve in both places.
* A broken internal link or anchor fails `make check`, like any other gate.
* Publishing changes what the public sees, so it happens only when the owner asks for it.

## Considered Options

* Material for MkDocs from nixpkgs
* Hugo
* mdBook

## Decision Outcome

Chosen option: "Material for MkDocs from nixpkgs", because the design proposal names it, nixpkgs carries it (mkdocs 1.6.1, mkdocs-material 9.7.7) with no Node toolchain, and its strict mode turns a broken link or anchor into a failed build.

1. **Strict builds in the check.** `mkdocs.yml` sets `strict: true` and validation that warns on a page missing from the nav, an unrecognised link and a missing anchor; strict mode turns each warning into a failure. `make docs-site` builds the site into a temporary directory and is part of `make check`. Links to files outside `docs/`, such as `AGENTS.md`, are absolute GitHub URLs. Headings use GitHub-style anchors (`pymdownx.slugs.slugify`), so the same link works on GitHub and on the site. The decision records are reached from `adr/README.md` rather than the nav, and are declared `not_in_nav`.
2. **The command reference comes from the command tree.** `docs/reference/commands.md` is generated from the cobra commands by `make docs`, and the test suite fails while the committed copy is stale. The site publishes that file as is.
3. **Pages built on pull requests, deployed on request.** `.github/workflows/pages.yml` builds the site on every pull request that touches `docs/`, `mkdocs.yml` or the flake, and deploys only on a manual dispatch or a `v*` tag. The build job reads the repository and nothing more; only the deploy job holds `pages: write` and `id-token: write`.
4. **mike is deferred.** The proposal pairs MkDocs with mike for versioned docs. With one released version there is nothing to switch between, so mike is added when a second version needs its own docs.
5. **The owner enables Pages.** The workflow deploys nothing until the owner sets the repository's Pages source to GitHub Actions and lets the `github-pages` environment deploy from `v*` tags; [GitHub settings](../maintainers/github-settings.md#documentation-site) has the steps. Nothing in the tree changes a setting.

### Consequences

* Good, because a broken link or anchor fails `make check` and the pull request, not the published site.
* Good, because the site needs no tool beyond the dev shell, at versions the flake lock pins.
* Good, because the pages stay plain Markdown and still read correctly on GitHub.
* Bad, because Material for MkDocs announced that MkDocs 2.0 will not run its plugins or themes; the site stays on mkdocs 1.6 as nixpkgs pins it, and moving off it would mean a new generator. `make docs-site` hides the announcement banner so the build output stays readable.
* Bad, because `mkdocs build --quiet` in mkdocs 1.6 also hides the warnings that strict mode counts, so the build runs without it and prints three info lines.
* Neutral, because until a second version exists the site shows the docs of the default branch at the time of the last deploy.

### Confirmation

`make docs-site` passes in the dev shell, and adding `[x](nope.md)` to a page makes it fail. `actionlint` and `zizmor --offline --min-severity low` pass on the Pages workflow, every action in it is pinned by commit SHA, and its deploy job runs only on `workflow_dispatch` or a `refs/tags/v` ref.

## More Information

The site's address once Pages is enabled is <https://gavindsouza.github.io/weg/>. The proposal's phase 13 line "publishes them with Material for MkDocs and mike" is the source of the choice; item 4 records the part deferred.
