# Changelog

All notable changes to `ghid-cli` are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.3.0] - 2026-12-21

### Added
- **Android SSOT executor with read-only CLI cache (contract v2).** Combos and payloads live on Android as the single source of truth; the CLI mirrors them into a local read-only cache via `sync`.
- **Schema registry and resource group help.** Agent-native command discovery with structured JSON contract v2, compact JSON output, and resource group help generated from the schema registry.
- **Reworked interactive TUI.**
  - Separate **Combos** and **Payloads** views (`Tab` or `p` to switch) with aligned columns and terminal-width clipping.
  - OS-aware combo filtering based on phone status (falling back to selected target platform, then system default).
  - Target switching with `t` (cycles registered targets and sends connect).
  - Quick send with `q` supporting full DSL sequences and inline `{PAYLOAD}` autocomplete (`Tab` to insert, `Up`/`Down` to cycle).
  - Interactive create/save flows for combos and payloads.
- **ADR-016** documenting the Android SSOT and agent-native CLI architecture.

### Changed
- Documented phone auto-wait timing (`~50ms/char` + `50ms` after text/payload steps) in `ghid schema grammar` and agent integration docs.
- Aligned `README.md`, `AGENTS.md`, `man/ghid.1`, and architecture/flow/troubleshooting docs with the SSOT model.
- TUI quit key is now `ctrl+c` only (`q` opens quick send).

### Removed
- Removed legacy `type` CLI command and schema entry in favor of `quick` and DSL sequences.
- Removed duplicate CLI-side combo/payload stores, vault/keychain storage, and obsolete TUI views.

## [0.1.0] - 2026-10-26

### Added
- Initial standalone release of `ghid-cli`, command-line companion and terminal UI for GhostHID.
