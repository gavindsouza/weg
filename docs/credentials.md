# Where weg keeps credentials

weg needs an API key and secret for each remote site. `weg remote login <url>` saves them; `weg remote clone`, `pull`, `push` and `status` read them back.

## Where the secret goes

- The system keyring (Secret Service on Linux, Keychain on macOS), when one is usable.
- Otherwise `~/.config/weg/credentials.toml`, created with mode 0600 (`$XDG_CONFIG_HOME/weg/` when that is set).

The file has one `[site."<host>"]` table per site host. Each table records which store holds that site's secret (`store = "file"` or `store = "keyring"`). A table recorded as `keyring` holds no key or secret. The keyring item is also keyed by host, not by URL.

Saving one site never drops another: the file is locked and replaced atomically for each save.

## Which credentials win

For one site, first match wins:

1. `--api-key` and `--api-secret`
2. `WEG_API_KEY` and `WEG_API_SECRET`
3. the export's own `.weg/credentials.toml` (for a clone that was not saved to a store)
4. the record for the host in the credentials file, read from the store it names

Each half (key, secret) takes its flag, else its variable. Both halves must be present to count.

## How weg decides keyring or file

Checked in this order; the first rule that applies decides.

| Rule | Store |
| --- | --- |
| `WEG_CREDENTIALS_STORE=file` or `=keyring` | what it says (forced) |
| `store = "file"` or `"keyring"` at the top of the credentials file | what it says (forced) |
| `CI` set to anything except empty, `0`, `false`, `no` | file |
| `SSH_CONNECTION` or `SSH_TTY` set | file |
| Linux: no `DBUS_SESSION_BUS_ADDRESS` | file |
| Linux: neither `DISPLAY` nor `WAYLAND_DISPLAY` | file |
| anything else (a desktop session) | keyring, after one probe |

The probe reads an item that normally does not exist, and gives up after 3 seconds. A missing item or a value means the keyring works. Any other answer (locked, no service, no reply) means the file, with one line on stderr saying why. Later keyring calls have a 15 second limit and fail with `keyring_timeout`.

Systems other than Linux and macOS always use the file.

## Choosing the store

```
WEG_CREDENTIALS_STORE=file weg remote login https://site.example.com
```

Or set it once, at the top of `credentials.toml`:

```toml
store = "file"
```

The environment variable wins over the file. A forced `keyring` that cannot be used is an error (`keyring_failed`, or `keyring_timeout` when it did not answer), never a quiet fall back to the file.

## Headless runs never touch the keyring

When the rules above choose the file because the session has no one to answer a prompt (CI, SSH, no bus, no display), weg does not call the keyring at all. That includes a site whose record says its secret is in the keyring. It stops with exit code 3 and code `keyring_unavailable`:

```
credentials for site.example.com are kept in the system keyring, which weg does not use in this session (CI is set); set WEG_API_KEY and WEG_API_SECRET, or WEG_CREDENTIALS_STORE=keyring
```

The remedies are the two environment variables, or `WEG_CREDENTIALS_STORE=keyring` if you know the keyring is reachable. `weg remote logout` for such a site is refused the same way, and keeps the record.

## Files written before this

Entries without a `store` key read as `file`, and `api_key` and `api_secret` are read where they are. Nothing is rewritten when you read. An entry moves to the keyring only when you run `weg remote login` for that site again and the keyring is the chosen store.

## What the commands print

```
Credentials for site.example.com saved in the system keyring
Credentials for site.example.com saved in /home/you/.config/weg/credentials.toml (readable only by you)
Credentials for site.example.com removed from the system keyring and /home/you/.config/weg/credentials.toml
Credentials for site.example.com are stored in the system keyring, as recorded in /home/you/.config/weg/credentials.toml
```

`weg remote status` prints the last form, or "Credentials come from WEG_API_KEY and WEG_API_SECRET", or "No credentials stored for <host>". A save that fell back to the file adds why: "; no usable keyring: SSH session". The lines name the place, never the secret; secrets do not appear in errors, events or `--json` output.

## Not tested

- macOS Keychain: it compiles and the keyring store is tested against go-keyring's mock, but no run on a Mac has happened.
- KDE ksecretd while the wallet is locked.
- A real on-screen unlock dialog left unanswered.
- Secret Service providers other than gnome-keyring (and the stub used for the timeout test).
