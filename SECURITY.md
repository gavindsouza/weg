# Security

## Reporting a vulnerability

Report it privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**. That opens a private advisory only the maintainer can see. Do not open a public issue or pull request for a vulnerability.

Include the weg version (`weg version --json`), what you did, what you expected and what happened. Say whether credentials, the files of a project or a remote site are exposed.

## Supported versions

Only the latest v2 release gets security fixes. Older releases and the v0 alphas do not.

## What weg verifies

- **Release archives.** Each release carries a checksums file. The install script and `weg self update` check the downloaded archive against it before they install anything, and refuse on a mismatch.
- **Build attestation.** The checksums file has a GitHub build provenance attestation (SLSA v1.0 Build Level 2; nothing higher is claimed). The install script and `weg self update` verify it when the GitHub CLI `gh` is installed, and say so when they skip it. You can check it yourself with `gh attestation verify`; see [docs/install.md](docs/install.md).
- **Tools.** `weg self install-tools` installs pinned versions of devbox and uv and checks their checksums.
- **Network.** `weg self update` contacts GitHub only. weg sends no telemetry.
- **Credentials.** API secrets live in the system keyring where there is one, or in a file with owner-only permissions, and are never printed.

weg does not sign its binaries and does not publish an SBOM.
