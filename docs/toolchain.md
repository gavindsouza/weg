# The toolchain

weg needs three tools to build a bench: Nix, devbox and uv. It installs two of them and only checks the third.

## What weg installs

devbox and uv, at the versions pinned in `internal/toolchain/pins.json`. Each pin names a release asset per platform and its SHA-256. weg downloads the asset, checks the digest, and refuses a mismatch without writing the tool. Then it extracts the one binary into:

```
$XDG_DATA_HOME/weg/tools/bin        (by default ~/.local/share/weg/tools/bin)
```

That is the only place the installer writes, besides a temporary directory it removes. It never runs `sudo`.

## PATH and shell files

weg puts that directory first on its own `PATH`, for its own processes only, and only once it exists. It never edits a shell rc file and never adds a Nix directory. To use the same devbox and uv in your own shell, add the directory to your `PATH` yourself.

## Nix is only checked

weg never installs Nix. When it is missing, `new`, `init` and `sync` refuse before writing anything and print:

```
sh <(curl --proto '=https' --tlsv1.2 -sSfL https://nixos.org/nix/install) --no-daemon
```

The installer may ask for root to create `/nix`, and it edits your shell profile files itself. weg never runs it.

## When weg installs

* `weg new` and `weg init` check first. On a terminal they say what is missing and ask. Off a terminal they refuse (exit 3) unless `--yes` is given, and print the upstream install command for each tool so you can install it yourself.
* `weg self install-tools` installs whatever of devbox and uv is missing, and reports Nix. Run it twice and the second run changes nothing.

## Doctor

`weg doctor` reports the toolchain as rows, next to the project's own:

| Row | Passes when |
|---|---|
| Config | the project's config parses |
| Devbox | `devbox.json` is present and devbox is installed |
| nix, devbox, uv | the tool is found; the message is its path and version, or the install hint |
| Environment, Apps, Sites | the bench matches the config |
| Services, process-compose | the services state is consistent |
| State | `.weg/state.json` is readable |
| Backups | always; the message is their size |

It exits non-zero when a row fails. Outside a project, on a bare machine too, it checks only the toolchain, so it can say what is missing before `weg new`.

## Updating weg

`weg self update` replaces a release build of weg with the latest release, after checking its checksum and, when `gh` is installed, its attestation. [Install and verify](install.md#update) has the flags, the JSON result and the cases where weg refuses.
