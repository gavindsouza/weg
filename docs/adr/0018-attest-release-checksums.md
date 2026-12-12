---
status: accepted
date: 2026-12-03
decision-makers: repository owner
---

# Release provenance: GoReleaser, one attestation over the checksums, and what `self update` checks

Source: rebuild proposal, phase 0, where it was record 0008.

## Context and Problem Statement

The design said the first release uses GoReleaser (checksums, SBOM), `actions/attest` and cosign, and that `self update` verifies SHA-256. It did not say what the attestation proves, which SLSA level the README may claim, how a user or `self update` checks it without `gh`, whether cosign adds anything, or what an SBOM costs. Today's `release.yml` builds four binaries in a matrix, runs `sha256sum weg-*` and uploads them, with no attestation or SBOM.

Tested on 2026-12-03 on Linux against the GitHub CLI's attested v2.106.0 release, with `gh`, cosign v3.1.6, syft 1.57.2 and a small Go verifier built on sigstore-go v1.4.1. Sources read: the `actions/attest` README (v4.2.2), GitHub's artifact-attestation docs, and the release workflows of the GitHub CLI, uv, GoReleaser and NVIDIA aicr. The attest action was not run: that needs a GitHub repository and a workflow run.

### What was established

- **What the attestation proves.** `actions/attest` signs an in-toto statement with a SLSA v1 provenance predicate, using a short-lived certificate issued to the workflow's identity (workflow path, ref, commit, runner type), logged in Rekor. It proves "this workflow, at this commit, on this kind of runner, produced these digests". It does not prove the source is free of malicious code, or that a rebuild gives the same bytes.
- **SLSA level.** GitHub documents attestations alone as SLSA v1.0 Build Level 2. Level 3 needs a reusable workflow that isolates the build. weg builds in its own workflow, so Level 2 is the claim.
- **One attestation for every archive.** `subject-checksums` over GoReleaser's checksums file creates one attestation naming every archive (source and README; GoReleaser uses it). That attestation does not name the checksums file itself.
- **The SHA-256 check is integrity only.** The checksums file comes from the same release as the archive, so anyone who can replace an archive can replace it too. The check catches corrupt and partial downloads; it does not authenticate the release.
- **Verification without `gh` works.** The Go verifier verified a real bundle with no network, and rejected a changed file, a wrong signer and GitHub's separate release attestation.
- **cosign** keyless signing of the checksums adds a signed checksums file and nothing else that the attestation bundle, shipped as a release asset, does not already give: `cosign verify-blob-attestation` verifies that bundle.
- **SBOM** generation costs about 0.6 s and 116 KB per binary.

## Decision Outcome

Accepted. The release job verifies `dist/` before the draft release is published, so no tag can publish an unverified release. The attest action itself runs for the first time on the first weg tag.

**Release workflow** (`.github/workflows/release.yml`, on `v*` tags, a read-only check job, then the job that signs and publishes, replacing the matrix build):

1. Permissions `contents: write`, `id-token: write`, `attestations: write`; `create-storage-record: false`, as the GitHub CLI does, so `artifact-metadata: write` is not needed.
2. Every action pinned by SHA; checkout with `fetch-depth: 0`; `actions/setup-go`; syft for the SBOM; GoReleaser with `release --clean`.
3. `.goreleaser.yaml`: `CGO_ENABLED=0`, `-trimpath`, `-s -w` plus version ldflags, `mod_timestamp` from the commit; linux and darwin, amd64 and arm64; `checksum` named `weg_<version>_checksums.txt` (sha256); `sboms` on archives; `release.draft: true`.
4. `actions/attest` with `subject-checksums: dist/weg_<version>_checksums.txt`.
5. **Verify `dist/` inside the job, before publishing, without downloading:** `sha256sum --ignore-missing -c` on the checksums file, then `gh attestation verify` on the linux amd64 archive with `--signer-workflow gavindsouza/weg/.github/workflows/release.yml --deny-self-hosted-runners`. Any failure fails the job and the draft stays a draft.
6. Copy the bundle to `dist/weg_<version>_attestation.sigstore.json`, upload it as a release asset, then publish the draft with `gh release edit <tag> --draft=false`.
7. A post-publish verify job, as GoReleaser runs, may be added as a smoke test. This draft-first arrangement is weg's own; the cited projects verify after publishing.

**User verification (README).** `gh attestation verify <archive> -R gavindsouza/weg --signer-workflow gavindsouza/weg/.github/workflows/release.yml`; success is exit code 0, with no output when piped. Without `gh`: `cosign verify-blob-attestation` with the release's bundle asset and the certificate identity of the exact tag.

**`self update`**

1. Resolve the release from the GitHub API and download the archive and the checksums file.
2. Always compare the archive's SHA-256 with its checksums line. A mismatch or a missing line aborts. The output says this checks the download's integrity, not its origin.
3. **Provenance check, opt-in.** `--verify-attestation` (or a config key) verifies the release's bundle asset with sigstore-go, compiled into the default binary. The policy is bound to the exact release being installed:
   - issuer `https://token.actions.githubusercontent.com`;
   - SAN `^https://github\.com/gavindsouza/weg/\.github/workflows/release\.yml@refs/tags/v<resolved version>$`, dots escaped;
   - predicate type `https://slsa.dev/provenance/v1`, enforced;
   - the archive's digest as the artifact, with signed certificate timestamps, a transparency-log entry and an observer timestamp each required.
4. Without the opt-in, or if the bundle cannot be fetched, the output says plainly that provenance was not checked.
5. The trusted root is an embedded `trusted_root.json`, refreshed by each weg release. Refreshing it at run time is a later feature.
6. A version older than the running one is refused unless the user passes an explicit flag.
7. The new binary is written to a temporary file in the same directory and renamed over the old one; writing into a running executable fails with ETXTBSY on Linux.
8. Refuse under Nix, as the design says.

**README claim, exactly:** "Release binaries are built by GitHub Actions on GitHub-hosted runners from the tagged commit; each archive has a signed SLSA build provenance attestation (SLSA v1.0 Build Level 2). Verify with `gh attestation verify ...`. `self update` always checks the download against the release checksums." Not "SLSA 3", "reproducible", "signed binaries" or "SBOM-verified".

**Deferred:** SLSA Level 3 and a reusable build workflow; provenance checks on by default in `self update`; cosign signing of the checksums file; macOS code signing and notarization; SBOM attestation; scheduled re-verification of past releases; a reproducibility check; Homebrew.

### Consequences

- The design's release paragraph drops cosign, states Level 2, adds the in-job verify gate and the bundle asset, and describes `self update` as above.
- The default binary grows by the sigstore-go verifier: about 13 MB, measured on a small test program, not on weg. The real figure is measured in phase 13 and stated in the docs.
- All four targets are cross-compiled on one Linux runner; darwin binaries are not built or run on macOS at release time. Accepted under the Linux-first rule and listed.
- The first weg tag confirms the certificate SAN and the subject count by reading the verify output as JSON.

## More Information

### Evidence

#### An attested release, verified with gh

```
$ sha256sum -c --ignore-missing gh_2.106.0_checksums.txt
gh_2.106.0_linux_amd64.tar.gz: OK
$ gh attestation verify gh_2.106.0_linux_amd64.tar.gz -R cli/cli ; echo exit=$?
exit=0                                   # nothing printed when stdout is not a terminal
$ gh attestation verify ... --signer-workflow cli/cli/.github/workflows/deployment.yml \
    --cert-oidc-issuer https://token.actions.githubusercontent.com --deny-self-hosted-runners
strict_exit=0
$ printf x >> t.tar.gz; gh attestation verify t.tar.gz -R cli/cli
Error: no attestations found             # exit 1
$ gh attestation verify gh_2.106.0_checksums.txt -R cli/cli
Error: no attestations found             # the checksums file is not a subject
```

`--format json`: predicate type `https://slsa.dev/provenance/v1`, signer SAN `https://github.com/cli/cli/.github/workflows/deployment.yml@refs/heads/trunk`, GitHub-hosted runner, a Rekor timestamp, and 21 subjects in one 13,990-byte bundle. That bundle was made with `subject-path`, not `subject-checksums`.

#### The attestations API

The unauthenticated API returned two attestations per digest: GitHub's release attestation (SAN `https://dotcom.releases.github.com`, no Rekor entry) and the build provenance. A client must select by identity. Shipping the bundle as a release asset avoids the API.

#### Go verifier

```
$ ./vbin sum t.tar.gz gh_2.106.0_checksums.txt
FAIL: t.tar.gz not in gh_2.106.0_checksums.txt
$ ./vbin attest <tar> <bundle> <tuf cache> '^https://github.com/cli/cli/.github/workflows/deployment.yml@refs/heads/trunk$'
verified; predicate: https://slsa.dev/provenance/v1
$ ./vbin attest t.tar.gz ...                     -> FAIL: provided artifact digests do not match digests in statement
$ ./vbin attest <tar> <bundle> ... '^https://github.com/evil/repo/.*'  -> FAIL: no matching CertificateIdentity found
$ ./vbin attest <tar> <release attestation bundle> ...  -> FAIL: not enough verified log entries from transparency log: 0 < 1
$ unshare -rn ./vfull attest <tar> <bundle> trusted_root.json '<regex>'   # no network
verified; predicate: https://slsa.dev/provenance/v1

stripped, CGO_ENABLED=0, linux/amd64:  net/http + sha256 only 5,886,112 bytes;  with sigstore-go 18,944,160 bytes
```

The test verifier printed the predicate type but did not enforce it, and its identity pattern accepted any ref; the `self update` policy above closes both.

#### cosign and SBOM

```
$ cosign verify-blob-attestation --bundle <bundle> --type slsaprovenance1 \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    --certificate-identity https://github.com/cli/cli/.github/workflows/deployment.yml@refs/heads/trunk <tar>
Verified OK
$ syft scan file:vbin -o spdx-json=vbin.spdx.json
wall=0.56s ; 116,031 bytes ; SPDX-2.3 ; 72 packages
```

### Not verified

- `actions/attest` with `subject-checksums` producing one multi-subject bundle and a usable `bundle-path`: README and GoReleaser's workflow only. The first weg tag settles it.
- weg's certificate SAN: predicted from other projects.
- `gh attestation verify` on files in `dist/` before the release is published, inside the job.
- The draft-then-publish sequence as a whole; whether `gh release download` can fetch a draft's assets (not relied on).
- The size of the verifier in the real weg binary.
- An embedded trusted root across a Sigstore key rotation.
- Offline `gh attestation verify --bundle --custom-trusted-root`.
- Reproducible builds; no reproducibility claim is made.
- SBOM timing on a CI runner.
- Immutable releases for weg's repository, which add a second, GitHub-signed release attestation: a settings choice not examined.
- macOS: nothing was run. Open: Gatekeeper behaviour for unsigned, un-notarized amd64 and arm64 binaries; the quarantine flag for browser downloads versus curl and `self update`; whether an unsigned arm64 binary runs after `self update` replaces it. Cheapest check: on a Mac, download a release candidate in a browser and with curl, then run `xattr -l`, `spctl --assess --type execute` and `weg version`.
