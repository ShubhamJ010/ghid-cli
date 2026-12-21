# ghid-cli

Agent-native executor and interface for [GhostHID](https://github.com/ShubhamJ010/ghost-hid).

GhostHID turns an Android phone into a physical Bluetooth HID keyboard and mouse. The Android app is the only source of truth for saved combos and payloads. `ghid` drives the phone over ADB (USB or Wi-Fi) to execute saved combos, run ad-hoc sequences, and send library edits to the app. It keeps only a read-only mirror cache for offline reads and dry-runs.

```mermaid
flowchart LR
    Host["Host (macOS) ghid CLI / Agents"] -- ADB --> Phone["Android Phone (API 28+)<br/>GhostHID app: library SSOT + HID service"]
    Phone -- Bluetooth Classic HID --> Target["Target Computer (Windows / macOS / Linux)"]
```

## Agent-native contract (schema 2.0.0)

- Discover the full contract at runtime: `ghid help`, `ghid help combos|payloads|devices`, `ghid help <command>`, `ghid schema --format json`, `ghid schema <command> --format json`, `ghid schema grammar --format json`.
- JSON when stdout is not a TTY; human output on a TTY. Override with `--json`, `--format json|table`, or `GHID_FORMAT`.
- Envelope: `{ok:true,data,meta:{schema_version,cli_version,request_id,latency_ms}}` or `{ok:false,error:{code,message,retryable,...},meta}`.
- Exit codes: `0` success, `1` runtime/not found/state, `2` transport (ADB/device), `3` validation/usage/confirmation.
- `--dry-run` previews cached steps without dispatching. Secure payloads show `•••••••• (device only)`; refs missing from cache show `resolved_on_phone`.
- Destructive commands require `--yes` in JSON/non-TTY mode (`confirmation_required`, exit 3).
- `--idempotency-key <key>` replays a successful mutating response for 10 minutes.
- Safety tiers (`read`, `write`, `destructive`) and all flags are in `ghid schema`.

See [docs/agent-integration.md](docs/agent-integration.md) for the full guide and [ADR-016](docs/decisions/ADR-016-android-ssot-agent-native-cli.md) for the design.

## Storage model

| Location | Role |
|---|---|
| Android app-private `filesDir/{combos,payloads}.json` | Source of truth |
| Android Keystore (`AndroidKeystoreVault`) | Secure payload values only |
| `Android/data/com.sj010.ghid/files/{combos,payloads}.json` | Scrubbed mirror written by the app |
| `~/.config/ghid/cache/{combos,payloads,meta}.json` | CLI read-only cache |
| `~/.config/ghid/config.json` | Host target-device config |

The CLI never saves combos or payloads locally and never pushes cache back to the phone.

## Install and setup

```bash
go build -o ghid ./cmd/ghid
go install ./cmd/ghid
./ghid install-bin          # ~/.local/bin/ghid symlink + man page
```

Enable USB or wireless ADB on the phone, then:

```bash
ghid setup                  # install latest release APK, grant permissions, start service, connect, sync cache
ghid sync                   # refresh local cache from the Android app (Android -> cache only)
```

## Commands

### Execute

```bash
ghid run "Open RustDesk"                       # saved combo, resolved on the phone
ghid run "Open RustDesk" --dry-run --format json
ghid exec '{win+r}{500ms}notepad{Enter}'       # ad-hoc sequence, not saved
ghid exec '{mod+s}' --os macos --dry-run
ghid exec '{ctrl+alt+del}{1s}{Escape}{USERNAME}{Tab}{PASSWORD}{Enter}' --set USERNAME=alice
ghid login                                     # saved Login combo (Keystore secrets stay on phone)
ghid lock
ghid sleep
```

### Library (Android SSOT)

```bash
ghid combos list --format json                 # refreshes cache unless --offline
ghid combos show "Login" --format json
ghid save "Open Terminal" '{mod+r}{500ms}terminal{Enter}' --desc "Open terminal" --os linux
ghid combos fav "Login"                        # --off false to unpin
ghid combos delete "Old" --yes

ghid payloads list --format json
ghid payloads show username --format json
printf '%s' 's3cret' | ghid payloads set password --secure --stdin
ghid payloads set WIN_SLEEP 02 --type raw
ghid payloads set username --clear
ghid payloads delete old_name --yes
```

`payloads set` accepts a positional value, `--stdin`, or `GHID_PAYLOAD_VALUE`. Secure values are base64-encoded to the app, stored only in Android Keystore, and never echoed. `payloads show` on a secure payload returns `secure_payload_device_only`.

### Input

```bash
ghid quick "hello"
ghid quick --raw "02"                          # 1 byte  -> Report 3 (System Control)
ghid quick --raw "cd00"                        # 2 bytes -> Report 4 (Consumer)
ghid quick --raw "08000f0000000000"            # 8 bytes -> Report 1 (Keyboard)
ghid raw cd00 --hold 3s
ghid click left                                # resting cursor position only
ghid click double
ghid mouse scroll-up
```

`click 100 200` returns `coordinates_not_supported` (exit 3). Coordinates and cursor movement are not supported.

### Devices, connection, diagnostics

```bash
ghid status --format json                      # exit 1 while HID link disconnected
ghid doctor --format json
ghid devices list|scan|add|select|delete
ghid connect [MAC] | disconnect | unpair --yes
ghid start | stop | restart
ghid logs --lines 100 | filelog
ghid setup | install-apk | install-bin | uninstall-bin | man
ghid help [resource|command]               # group help lists actions and flags from the registry
ghid schema [command|grammar]
```

## Sequence grammar

```text
user{Tab}{PASSWORD}{Enter}{500ms}{mod+s}{WIN_SLEEP}
```

1. Plain text outside braces is typed literally; `{{` escapes `{`.
2. `{500ms}`, `{1s}`, `{0.5s}` are delays.
3. `{mod+s}`, `{ctrl+alt+del}`, `{cmd+space}` are chords; `mod` = Command on macOS, Ctrl on Windows/Linux.
4. Keys include `{Tab}`, `{Enter}`, `{Escape}`, `{F1}`..`{F24}`, media keys (`{VolumeUp}`, `{playpause}`), and mouse actions (`{click-left}`, `{scroll-up}`).
5. Other braced identifiers (`{PASSWORD}`, `{WIN_SLEEP}`) are payloads resolved on the phone.
6. `{TOKEN:duration}` holds momentary tokens (e.g. `{WIN_SLEEP:3s}`).

Full token list: `ghid schema grammar --format json`.

## Interactive mode

Running `ghid` with no arguments on a TTY opens a cached-library dashboard:

- `Enter` runs the selected saved combo, or sends the selected `{PAYLOAD}` in the Payloads view
- `n` opens a create/update form for the current view: combo name, sequence, OS; or payload name, value, type, Keystore toggle (secure values are masked and never printed)
- `Tab` / `p` switches between the Combos and Payloads views
- `t` switches to the next registered target
- `q` opens quick send (sequence DSL; payload names autocomplete inside `{` with Tab)
- `r` refreshes the cache from the phone
- `ctrl+c` quits

In the form: `Enter` saves to the phone, `Tab` / `Shift+Tab` moves between fields, `←` / `→` changes options, and `Esc` cancels. Combo sequences also get payload autocomplete on `{`.

## Building and docs

Prerequisites: Go 1.21+ (built and verified with Go 1.27).

```bash
gofmt -w cmd internal && go vet ./... && go build ./...
```

Docs index: [docs/README.md](docs/README.md). Manual: `man ghid`.

License: MIT
