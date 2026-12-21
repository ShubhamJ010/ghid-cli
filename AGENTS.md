# AGENTS.md

GhostHID = Android phone as Bluetooth HID keyboard + mouse.
`ghid` (Go, this Mac) → ADB → `com.sj010.ghid` on phone → Bluetooth HID → target PC.

One Android app only: the non-headless Material 3 app in `android/` (launcher UI + always-on
`HidService`). The old `com.sj010.ghid_headless` app, its `src/`, `res/`, root
`AndroidManifest.xml` and the zero-Gradle build were deleted with no backward compatibility —
Go, docs and build all speak `com.sj010.ghid` only. Want a UI-less gateway? Code your own from
`docs/prompts/headless-android-app.md`.

Status: alpha. Big refactors welcome. **No tests (unit or integration) — this repo has none, do not add any.** Verify by building, then exercising the CLI/JSON contract and the real device. Update docs, keep JSON contract stable in same change.

## Repo map

| Path | Job |
|---|---|
| `cmd/ghid` | binary entry |
| `internal/cli` | command registry (`schema.go`), handlers (`commands.go`), envelopes, exit codes, idempotency |
| `internal/library` | combo/payload models shared with the phone mirror, validation, OS helpers |
| `internal/cache` | read-only mirror cache at `~/.config/ghid/cache` |
| `internal/gateway` | `Controller` interface, validation, ADB calls |
| `internal/adb` | adb transport, broadcasts, library mirror read |
| `internal/hid` | key tokens, combo/mouse/text parsers, step descriptions |
| `internal/tui` | cached-list dashboard (run / quick / new combo & payload forms / refresh / target switch / quit) |
| `internal/config` | host device config (`~/.config/ghid/config.json`) |
| `../ghost-hid` | Companion Android app: Compose UI + `service/HidService` + `service/HidCommandReceiver` |
| `../ghost-hid/build.sh` | Gradle release build (`:app:assembleRelease` → `build/ghost-hid.apk`) |
| `docs/` | architecture, flows, protocol, agent integration, ADRs, prompts (`docs/prompts/`) |

Layer rule: `cli → gateway → adb → broadcast → Kotlin`. No direct `adb` calls from CLI/TUI. No business logic in `cmd/ghid`.
SSOT rule: the Android app owns saved combos and payloads in app-private storage (`filesDir`); secure values live only in Android Keystore. The CLI keeps only a read-only mirror cache and never pushes cache back. Library commands: `combo_save`, `combo_fav`, `combo_delete`, `payload_save`, `payload_delete`, `state_export`.

## Core commands

```bash
cd /Users/sj/Desktop/ws/ghost-hid

gofmt -w cmd internal
go vet ./...
go build ./...
(cd ../ghost-hid && ./build.sh)  # release APK -> ghost-hid/build/ghost-hid.apk
```

## Update CLI on this Mac

```bash
cd /Users/sj/Desktop/ws/ghid/ghid-cli
gofmt -w cmd internal
go vet ./...
go build -o ghid ./cmd/ghid
go install ./cmd/ghid
./ghid install-bin
hash -r
ghid --version
```

Two install paths exist:

- `go install` → `~/go/bin/ghid` (copy)
- `./ghid install-bin` → `~/.local/bin/ghid` (symlink to repo binary) + man page

`~/go/bin` usually wins in PATH. Update both, or `rm ~/go/bin/ghid` once to use symlink only.
Resolve with `which ghid`.

## Device Setup & Remote APK Installation

No local APK builds or stale candidates needed. `ghid` fetches releases directly from `ShubhamJ010/ghost-hid`:

```bash
# Automated setup (installs APK from GitHub release, grants runtime permissions, starts service, connects)
ghid setup

# Or target a specific MAC address:
ghid setup 38:FC:98:E8:E3:87

# Direct APK install from latest release:
ghid install-apk
```

If HID descriptor, report IDs, subclass, or mouse support changed:
**unpair GhostHID on Windows, then pair again.** Old pairing caches old descriptor. Kotlin-only or UI changes need install + restart, not re-pair.

## TUI

With no arguments on a TTY, `ghid` opens a cached-library dashboard:
- Enter: run the selected saved combo on the phone, or send the selected `{PAYLOAD}` in the Payloads view
- `n`: open a create/update form for the current view (combo: name, sequence, OS; payload: name, value, type, Keystore toggle)
- `Tab` / `p`: switch between Combos and Payloads views
- `t`: switch to the next registered target and connect
- `q`: quick send (sequence DSL with cached payload autocomplete on `{` and Tab)
- `r`: refresh the cache from the Android app mirror
- `ctrl+c`: quit

Form: Enter saves to the phone, Tab/Shift+Tab moves fields, left/right changes options, Esc cancels. Secure payload values are masked in the form and never echoed or cached.

## Agent JSON contract (schema 2.0.0)

The CLI is an agent-native executor/interface. Discover the contract at runtime:
`ghid schema --format json`, `ghid schema <command> --format json`, `ghid schema grammar --format json`.

Progressive help: `ghid help` (top level), `ghid help <resource>` (`combos`, `payloads`, `devices`; lists each action, args, flags, tier, dry-run and idempotency from the registry), `ghid help <action>` or `<action> --help`, then `ghid schema <action>` for typed JSON.

- Output: JSON whenever stdout is not a TTY; human output on a TTY. Override with `--json`, `--format json|table`, `GHID_FORMAT`.
- Envelope: `{ok:true,data,meta:{schema_version,cli_version,request_id,latency_ms}}` or `{ok:false,error:{code,message,retryable,...},meta}`.
- Exit codes: `0` ok, `1` runtime/not found/state, `2` transport (ADB/device), `3` validation/usage/confirmation. `status` exits 1 while the HID link is disconnected and puts the snapshot in `error.context`.
- `--dry-run` on mutating/execution commands resolves steps from cache and dispatches nothing. Secure payloads preview as `•••••••• (device only)`; refs missing from cache show `resolved_on_phone`.
- Destructive commands need `--yes` in JSON/non-TTY mode; otherwise `confirmation_required` (exit 3). On a TTY they prompt.
- `--idempotency-key` on mutating commands replays the successful response for 10 minutes; different args with the same key return `idempotency_key_reuse`.
- Secure payload rules: `payloads list` omits values (`value_location: "android_keystore"`); `payloads show` on a secure payload fails with `secure_payload_device_only`; `payloads set --secure` takes the value from arg, `--stdin`, or `GHID_PAYLOAD_VALUE` and never echoes it.
- `click` operates at the resting cursor position; coordinate attempts return `coordinates_not_supported` (exit 3).
- `sync` refreshes cache from the Android mirror only.

```bash
ghid help combos
ghid schema --format json
ghid exec '{win+s}{700ms}rustdesk{400ms}{enter}' --dry-run --format json
ghid save "Open RustDesk" '{win+s}{700ms}rustdesk{400ms}{enter}' --format json
ghid combos list --format json
ghid run "Open RustDesk" --format json
ghid payloads set password --secure --stdin --format json
ghid combos delete "Open RustDesk" --yes --format json
```

Combo grammar: unified bracket sequence DSL `{chord}`, `{delay}`, `literal text`, `{PAYLOAD}`.
Delays: `{100ms}`, `{1s}`, `{0.5s}`. Parameterized duration: `{TOKEN:duration}` (e.g. `{WIN_SLEEP:3s}`, `{VolumeUp:1.5s}`, `{mod+s:500ms}`).
Cross-platform modifiers: `mod` (cmd on macOS, win on Windows/Linux), `ctrl`, `alt`/`opt`, `shift`.
Payload references: `{NAME}` (e.g. `{PASSWORD}`, `{WIN_SLEEP}`, `{PLAY_PAUSE}`).

## Engineering rules

- **No tests, unit or integration.** Do not write `_test.go`, `src/test`, `src/androidTest`, mocks/fakes for tests, or test dependencies. Verify behavior by building and running the real thing (CLI, JSON output, ADB device).
- One source of truth per concept. Tokens in `hid`, command registry in `cli/schema.go`, saved library in the Android app, cache in `cache`, transport in `adb`.
- Prefer pure parsers/validators. Side effects at edges.
- Keep `gateway.Controller` small. Add method only when CLI truly needs it.
- New command → add to the registry in `internal/cli/schema.go` (drives parsing, help, schema); update `man/ghid.1`, `README.md`, and `docs/agent-integration.md` if the JSON shape changes.
- Preserve one-shot `ghid exec "{win+d}"`.
- Commit style: `feat:`, `fix:`, `refactor:`, `docs:`.
- Alpha means large refactors OK. Do not leave half-migrated layers, dead code, or duplicate parsers.
- **Android APK deployment & testing rule**: Android Package Manager (`adb install -r`) preserves existing processes in memory. Whenever deploying an APK, ALWAYS run `adb shell am force-stop com.sj010.ghid` before starting the app or testing via ADB/CLI so that newly compiled bytecode is executed rather than stale code in memory.
- **Momentary HID report auto-release & hold semantics**: HID raw reports are stateful switch reports. Momentary actions like Consumer Control Report 4 (e.g. `cd00` Play/Pause) or System Control Report 3 (e.g. `02` System Sleep) MUST be released with a zero report (`0000` / `00`) after ~60ms. `HidService.sendRawReport` automatically sends this zero release for non-zero Report 3 and Report 4 payloads. To hold buttons (e.g. Mac/Windows power/sleep hold for 3-5 seconds, Volume ramp, key repeat), use the parameterized duration suffix `{TOKEN:duration}` in sequence strings or `--hold <duration>` in CLI `ghid raw <hex> --hold 3s` / `--el hold_ms <ms>` in ADB.

## Android app design & iteration rules

- **Super new app & fast evolution**: Actively listen to user feedback and iterate immediately on the go.
- **Zero backward compatibility constraints for Android UI**: Do not preserve deprecated UI elements or hold onto legacy screens when the user asks to remove or change them (e.g. gateway terminal log completely removed from dashboard).
- **Material 3 Expressive shapes & styling**: Use official Google M3 Expressive shape catalog (4-petal clovers, scallops, soft diamonds, arches, soft triangles, hearts, pentagons, concave squircles) and vibrant high-contrast cyberpunk dark palettes.
- **Always verify on real connected device**: When APK is deployed to ADB device, take screenshots, review visual alignment, and polish touch targets directly.

## Gotchas

- Global flags (`--json`, `--format`, `--serial`/`-s`, `--idempotency-key`) are stripped anywhere in argv; text containing those exact tokens can break.
- Combo timestamps stored UTC. Local clock may show behind.
- `ghost-hid/build.sh` runs Gradle `:app:assembleRelease` and copies the release APK to `ghost-hid/build/ghost-hid.apk`. `ghid install-apk` resolves it and deploys release builds only (never debug).
- TUI is a cached-library dashboard with inline save forms. `ctrl+c` exits.
- Mouse needs report ID `2`; keyboard report ID `1`. Wrong descriptor = no mouse.
- `ghid combos` bare lists (`combos list`); `ghid` bare opens the TUI on a TTY only.

## Done checklist

- [ ] `gofmt` clean
- [ ] `go vet ./...` + `go build ./...` clean
- [ ] CLI rebuilt + installed in both paths
- [ ] APK rebuilt + installed if Kotlin/res/manifest changed
- [ ] service restarted + reconnected
- [ ] docs/man/help updated
- [ ] JSON output still parseable, exit codes unchanged
