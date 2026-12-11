# Install and verify weg

This page covers weg itself: how to install it, how to check what you installed, how to update it, and how to get shell completion.

!!! note "No v2 release is tagged yet"
    weg v2.0 is a pre-release. Until the first v2 release is published on GitHub, the install script and `weg self update` have nothing to download. Build from a checkout (see [Getting started](getting-started.md)), or use `go install` or the Nix flake below, which build from source.

## Install

### The install script

```sh
curl -fsSL https://raw.githubusercontent.com/gavindsouza/weg/main/scripts/install.sh | sh
```

The script finds your OS and architecture, downloads the release archive and its checksums file over HTTPS, and refuses to install when the checksum does not match. It installs `weg` into `~/.local/bin`. It never asks for root and never edits shell files; when the install directory is not on your `PATH`, it prints the line to add.

| Variable | Meaning |
|---|---|
| `WEG_VERSION` | the release to install, such as `v2.0.0`; default the latest |
| `WEG_INSTALL_DIR` | where `weg` goes; default `~/.local/bin` |
| `WEG_NO_ATTESTATION` | set to skip the attestation check even when `gh` is installed |

When the GitHub CLI `gh` is installed, the script also verifies the release's build attestation. Without `gh` it says so and installs on the checksum alone.

### From source

```sh
go install github.com/gavindsouza/weg@latest
```

A `go install` build reports the module version from Go's build information in `weg version`.

### With Nix

```sh
nix run github:gavindsouza/weg -- version
nix profile install github:gavindsouza/weg
```

## Verify a release

Release binaries are built by GitHub Actions on GitHub-hosted runners from the tagged commit; each archive has a signed SLSA build provenance attestation (SLSA v1.0 Build Level 2). Nothing higher is claimed. This is provenance for where the binary was built; it is not a claim about reproducible builds, signed binaries or an SBOM.

Download the archive and the checksums file of a release, then run both checks in the directory that holds them:

```sh
sha256sum -c --ignore-missing weg_<v>_checksums.txt
gh attestation verify weg_<v>_linux_amd64.tar.gz --repo gavindsouza/weg --signer-workflow gavindsouza/weg/.github/workflows/release.yml
```

Replace `<v>` with the version, for example `2.0.0`. The checksum proves the download is intact. The attestation proves it was built by the release workflow of this repository.

## Update

```sh
weg self update --check
weg self update
```

`weg self update` finds the latest release through the GitHub API with no credentials, downloads it, checks it against the release's checksums file and, when `gh` is installed, against its attestation, and only then replaces the binary. The old binary stays until the new one runs `weg version` successfully, and is put back otherwise. `--verify-attestation` makes the attestation check required, so it fails when `gh` is missing. weg contacts GitHub only, and sends no telemetry.

`--check` only reports and changes nothing. With `--json`, stdout carries one object with these fields: `current`, `latest`, `update_available`, `updated`, `path`, `checksum` (`verified` or `not_checked`) and `attestation` (`verified`, `skipped` or `not_checked`).

It refuses, exit 3, and names the command that fits, when weg was built from source, was installed by Nix or a package manager, or sits in a directory it cannot write.

## Platforms

- Linux, amd64 and arm64, is the first platform.
- macOS on Apple silicon (arm64) is supported and lightly tested. There is no Intel macOS build.
- There is no Windows build.

## Shell completion

weg prints the completion script and writes no file. Add one line to your shell's startup file:

```sh
source <(weg completion bash)
source <(weg completion zsh)
weg completion fish | source
```

For bash that line goes in `~/.bashrc` and needs the bash-completion package; for zsh it goes in `~/.zshrc` after `compinit`; for fish it goes in `~/.config/fish/config.fish`.

## Version

```sh
weg version
weg version --json
```

A release build prints its version, commit and build date; a build from source says `dev`, or the module version for `go install`.
