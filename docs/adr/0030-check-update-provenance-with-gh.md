---
status: accepted
date: 2026-12-12
decision-makers: repository owner
---

# Check update provenance with gh

Amends items 3 and 5 of the `self update` part of [0018](0018-attest-release-checksums.md).

## Context and Problem Statement

ADR 0018 decided that `self update --verify-attestation` verifies the release's attestation bundle with sigstore-go compiled into weg, against an embedded trusted root that each release refreshes. Building `self update` and the install script raised three questions: is that verifier worth its cost in weg, how does the install script, which is POSIX sh, check the same thing, and where does `internal/selfupdate` sit in the architecture gates?

## Decision Drivers

* The checksum proves an intact download, not its origin; provenance must be checkable by both install routes, with the same policy.
* Every tool and module the build needs comes pinned through the flake; nothing is fetched outside Nix.
* A gate file may only tighten: `scripts/gate-compare.sh` fails a new component that widens what a package may import.
* No weg release exists yet, so no real attestation can be verified before the first tag.

## Considered Options

* sigstore-go compiled into weg, as 0018 decided
* `gh attestation verify`, run when gh is installed
* No provenance check in `self update`; document the manual command only

## Decision Outcome

Chosen option: "`gh attestation verify`, run when gh is installed", because it gives `self update` and the install script one policy with no new dependency in weg.

1. **Provenance through gh.** `self update` and `scripts/install.sh` run `gh attestation verify <archive> --repo gavindsouza/weg --signer-workflow gavindsouza/weg/.github/workflows/release.yml --source-ref refs/tags/<tag> --deny-self-hosted-runners`, with `--bundle` when the release ships the bundle asset. The check is bound to the release workflow at the exact tag being installed. It runs whenever gh is on `PATH`; when gh is missing the output says the check was skipped and that the checksum proves integrity only. `self update --verify-attestation` makes it required: without gh the update fails before anything is replaced. A failed check also replaces nothing.
2. **sigstore-go is not compiled in.** It would add a large module graph fetched outside Nix and grow the binary by about 13 MB (measured on a test program in 0018). This replaces 0018 item 3 (sigstore-go in the default binary) and item 5 (an embedded trusted root refreshed by each release): gh brings its own trusted root.
3. **Where the code lives.** `internal/selfupdate` is in the `toolchain` component of `.go-arch-lint.yml`, next to `internal/toolchain`, because both download and check release archives and need the same imports (`net/http`, `run`, `fsutil`, `errs`). A component of its own would make the `cli/self` component gain a new dependency entry in a gate file, which `scripts/gate-compare.sh` must then judge against the base branch; sharing the component adds no entry, so the comparison sees nothing new to judge. `internal/cli/self` already depends on that component for `install-tools`, so it imports `internal/selfupdate` with no change to the architecture config.
4. **Unverified until the first tag.** The release attestation, its bundle asset and the certificate identity `gh` checks are not proven until the first weg tag runs the release workflow. Until then the gh call is proven only against fakes.

### Consequences

* Good, because the install script and `self update` check the same identity in the same way, and a user can run the same command by hand.
* Good, because weg stays a single static binary with no Sigstore modules or embedded trust material to keep fresh.
* Bad, because provenance depends on gh being installed; a user without it gets the checksum only, and is told so.
* Bad, because gh's own trusted root and its network use (it may fetch attestations from GitHub when no bundle is given) are outside weg's control.
* Neutral, because 0018's offline cosign route for users is unchanged.

### Confirmation

`internal/selfupdate` tests run the gh call against a fake runner: the exact arguments, a rejected attestation that leaves the old binary, and `--verify-attestation` without gh refusing. `scripts/install.sh` tests do the same with a fake gh. `scripts/gate-compare.sh` reports no loosening. The first tag confirms the real verification.

## More Information

The check itself is `internal/selfupdate/attest.go` and the attestation block of `scripts/install.sh`. The proposal's gate line naming sigstore-go as confined to `selfupdate` no longer applies, since nothing imports it.
