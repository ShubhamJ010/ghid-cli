package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

type paramSpec struct {
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases,omitempty"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Default     any      `json:"default,omitempty"`
	Description string   `json:"description,omitempty"`
}

type argSpec struct {
	Name        string `json:"name"`
	Required    bool   `json:"required"`
	Description string `json:"description,omitempty"`
}

type commandSpec struct {
	Name       string
	Aliases    []string
	Summary    string
	Tier       string // read, write, destructive
	Mutating   bool
	Idempotent bool
	DryRun     bool
	Args       []argSpec
	Params     []paramSpec
	Examples   []string
	run        func(*App, *invocation) int
}

var groupAliases = map[string]string{
	"combo":    "combos",
	"combos":   "combos",
	"payload":  "payloads",
	"payloads": "payloads",
	"device":   "devices",
	"devices":  "devices",
}

var commandTable = []*commandSpec{
	{
		Name: "status", Summary: "Show ADB gateway, HID link and cache status", Tier: "read",
		run: runStatus,
	},
	{
		Name: "doctor", Summary: "Run hardware, transport and cache health checks", Tier: "read",
		run: runDoctor,
	},
	{
		Name: "schema", Summary: "Print the machine-readable CLI schema (all commands or one)", Tier: "read",
		Args:     []argSpec{{Name: "target", Description: "command name, or 'grammar' for the sequence DSL tokens"}},
		Examples: []string{"ghid schema", "ghid schema run", "ghid schema grammar"},
		run:      runSchema,
	},
	{
		Name: "help", Summary: "Print human help (top level or one command)", Tier: "read",
		Args: []argSpec{{Name: "command", Description: "command name"}},
		run:  runHelp,
	},
	{
		Name: "sync", Summary: "Refresh the local cache from the Android app mirror (Android -> CLI only)", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params:   []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without contacting the phone"}},
		Examples: []string{"ghid sync", "ghid sync --dry-run"},
		run:      runSync,
	},
	{
		Name: "run", Summary: "Execute a saved combo by name on the phone", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "name", Required: true, Description: "saved combo name on the Android app"}},
		Params: []paramSpec{
			{Name: "set", Type: "string_array", Description: "Ephemeral payload override NAME=VALUE (repeatable; value crosses ADB, prefer phone payloads for secrets)"},
			{Name: "dry-run", Type: "bool", Description: "Resolve steps from cache without dispatching"},
		},
		Examples: []string{"ghid run \"Open RustDesk\"", "ghid run Login --dry-run"},
		run:      runSavedCombo,
	},
	{
		Name: "exec", Summary: "Execute an ad-hoc bracket sequence without saving it", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "sequence", Required: true, Description: "bracket DSL sequence, e.g. '{mod+s}{700ms}rustdesk{Enter}'"}},
		Params: []paramSpec{
			{Name: "os", Aliases: []string{"o"}, Type: "string", Description: "Target OS grammar: windows, macos, linux"},
			{Name: "set", Type: "string_array", Description: "Ephemeral payload override NAME=VALUE (repeatable)"},
			{Name: "dry-run", Type: "bool", Description: "Resolve steps without dispatching"},
		},
		Examples: []string{"ghid exec '{win+r}{500ms}notepad{Enter}'", "ghid exec '{mod+s}' --os macos --dry-run"},
		run:      runAdHocCombo,
	},
	{
		Name: "save", Summary: "Create or update a named combo in the Android app library", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{
			{Name: "name", Required: true, Description: "combo name (max 40 chars)"},
			{Name: "sequence", Required: true, Description: "bracket DSL sequence"},
		},
		Params: []paramSpec{
			{Name: "os", Aliases: []string{"o"}, Type: "string", Description: "Target OS tag: windows, macos, linux"},
			{Name: "emoji", Aliases: []string{"e"}, Type: "string", Description: "Optional emoji icon"},
			{Name: "desc", Aliases: []string{"description", "d"}, Type: "string", Description: "Optional description"},
			{Name: "fav", Type: "bool", Description: "Mark the combo as favorite"},
			{Name: "dry-run", Type: "bool", Description: "Validate and preview without saving"},
		},
		Examples: []string{"ghid save \"Open Terminal\" '{mod+r}{500ms}terminal{Enter}' --desc 'Open terminal'"},
		run:      runSaveCombo,
	},
	{
		Name: "login", Summary: "Run the saved Login combo on the phone (secure values stay on phone)", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params:   []paramSpec{{Name: "dry-run", Type: "bool", Description: "Resolve steps from cache without dispatching"}},
		Examples: []string{"ghid login", "ghid login --dry-run"},
		run:      runLogin,
	},
	{
		Name: "lock", Summary: "Send the lock shortcut", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runLock,
	},
	{
		Name: "sleep", Summary: "Send the hardware sleep sequence", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runSleep,
	},
	{
		Name: "combos.list", Aliases: []string{"ls"}, Summary: "List saved combos from the Android app (cached mirror)", Tier: "read",
		Params: []paramSpec{
			{Name: "os", Aliases: []string{"o"}, Type: "string", Description: "Filter by target OS: windows, macos, linux"},
			{Name: "offline", Type: "bool", Description: "Read cache only; do not refresh from the phone"},
		},
		Examples: []string{"ghid combos list", "ghid combos list --os macos"},
		run:      runCombosList,
	},
	{
		Name: "combos.show", Aliases: []string{"get"}, Summary: "Show one saved combo and its resolved HID steps", Tier: "read",
		Args:     []argSpec{{Name: "name", Required: true, Description: "combo name"}},
		Params:   []paramSpec{{Name: "offline", Type: "bool", Description: "Read cache only"}},
		Examples: []string{"ghid combos show Sleep"},
		run:      runCombosShow,
	},
	{
		Name: "combos.fav", Summary: "Pin or unpin a combo on the phone", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "name", Required: true, Description: "combo name"}},
		Params: []paramSpec{
			{Name: "off", Type: "bool", Description: "Unpin instead of pin"},
			{Name: "dry-run", Type: "bool", Description: "Preview without changing the phone"},
		},
		run: runCombosFav,
	},
	{
		Name: "combos.delete", Aliases: []string{"rm"}, Summary: "Delete a combo from the Android app library (destructive)", Tier: "destructive", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "name", Required: true, Description: "combo name"}},
		Params: []paramSpec{
			{Name: "yes", Aliases: []string{"y", "force"}, Type: "bool", Description: "Confirm destructive delete (required in non-TTY/JSON mode)"},
			{Name: "dry-run", Type: "bool", Description: "Preview without deleting"},
		},
		run: runCombosDelete,
	},
	{
		Name: "payloads.list", Aliases: []string{"ls"}, Summary: "List payloads from the Android app (secure values stay on phone)", Tier: "read",
		Params:   []paramSpec{{Name: "offline", Type: "bool", Description: "Read cache only"}},
		Examples: []string{"ghid payloads list"},
		run:      runPayloadsList,
	},
	{
		Name: "payloads.show", Aliases: []string{"get"}, Summary: "Show one payload; secure payload values are device-only", Tier: "read",
		Args:     []argSpec{{Name: "name", Required: true, Description: "payload name"}},
		Params:   []paramSpec{{Name: "offline", Type: "bool", Description: "Read cache only"}},
		Examples: []string{"ghid payloads show username"},
		run:      runPayloadsShow,
	},
	{
		Name: "payloads.set", Summary: "Save a payload into the Android app (secure values go to Keystore)", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{
			{Name: "name", Required: true, Description: "payload name (letters, digits, _ or -)"},
			{Name: "value", Description: "payload value; prefer --stdin or GHID_PAYLOAD_VALUE for secrets"},
		},
		Params: []paramSpec{
			{Name: "secure", Type: "bool", Description: "Store the value in Android Keystore (never leaves the phone)"},
			{Name: "type", Aliases: []string{"t"}, Type: "string", Default: "type", Description: "Payload type: type or raw"},
			{Name: "stdin", Type: "bool", Description: "Read the value from stdin"},
			{Name: "clear", Type: "bool", Description: "Clear the value"},
			{Name: "dry-run", Type: "bool", Description: "Validate and preview without saving"},
		},
		Examples: []string{"printf '%s' 's3cret' | ghid payloads set password --secure --stdin", "ghid payloads set WIN_SLEEP 02 --type raw"},
		run:      runPayloadsSet,
	},
	{
		Name: "payloads.delete", Aliases: []string{"rm"}, Summary: "Delete a payload from the Android app (destructive)", Tier: "destructive", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "name", Required: true, Description: "payload name"}},
		Params: []paramSpec{
			{Name: "yes", Aliases: []string{"y", "force"}, Type: "bool", Description: "Confirm destructive delete (required in non-TTY/JSON mode)"},
			{Name: "dry-run", Type: "bool", Description: "Preview without deleting"},
		},
		run: runPayloadsDelete,
	},
	{
		Name: "quick", Aliases: []string{"q"}, Summary: "Type text through the virtual keyboard; --raw sends a hex HID report", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "text", Required: true, Description: "text, or hex report with --raw"}},
		Params: []paramSpec{
			{Name: "raw", Aliases: []string{"r"}, Type: "bool", Description: "Treat text as a raw hex HID report"},
			{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"},
		},
		run: runQuick,
	},
	{
		Name: "raw", Summary: "Send a raw HID report (Report ID inferred from byte length)", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "hex", Required: true, Description: "2, 4, 8 or 16 hex chars"}},
		Params: []paramSpec{
			{Name: "hold", Type: "string", Description: "Hold duration, e.g. 500ms or 3s"},
			{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"},
		},
		run: runRaw,
	},
	{
		Name: "click", Summary: "Click at the resting cursor position (no coordinates supported)", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "button", Description: "left, right, middle, double"}},
		Params: []paramSpec{
			{Name: "button", Aliases: []string{"b"}, Type: "string", Description: "Button: left, right, middle, double"},
			{Name: "double", Aliases: []string{"d"}, Type: "bool", Description: "Double click"},
			{Name: "count", Aliases: []string{"c"}, Type: "int", Description: "Number of clicks (default 1)"},
			{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"},
		},
		run: runClick,
	},
	{
		Name: "mouse", Summary: "Send a mouse gesture (click-left, scroll-up, double-click, ...)", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args:   []argSpec{{Name: "action", Required: true, Description: "mouse action token"}},
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runMouse,
	},
	{
		Name: "connect", Summary: "Connect Bluetooth HID to the target device", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args:   []argSpec{{Name: "address", Description: "target Bluetooth MAC (default: selected device)"}},
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runConnect,
	},
	{
		Name: "disconnect", Summary: "Disconnect Bluetooth HID from the target", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runDisconnect,
	},
	{
		Name: "unpair", Summary: "Remove the Bluetooth pairing bond on the phone", Tier: "destructive", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{
			{Name: "yes", Aliases: []string{"y", "force"}, Type: "bool", Description: "Confirm destructive action"},
			{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"},
		},
		run: runUnpair,
	},
	{
		Name: "start", Summary: "Start the Android HID foreground service", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runService,
	},
	{
		Name: "stop", Summary: "Stop the Android HID foreground service", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runService,
	},
	{
		Name: "restart", Summary: "Restart the Android HID foreground service", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without dispatching"}},
		run:    runService,
	},
	{
		Name: "devices.list", Aliases: []string{"ls"}, Summary: "List registered target devices (host config)", Tier: "read",
		run: runDevices,
	},
	{
		Name: "devices.scan", Aliases: []string{"paired"}, Summary: "Scan bonded Bluetooth devices on the phone", Tier: "read",
		run: runDevices,
	},
	{
		Name: "devices.add", Summary: "Register a target device in host config", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Params: []paramSpec{
			{Name: "name", Type: "string", Required: true, Description: "Friendly device name"},
			{Name: "addr", Type: "string", Required: true, Description: "Bluetooth MAC address"},
			{Name: "os", Type: "string", Default: "windows", Description: "Target OS: windows or macos"},
			{Name: "select", Type: "bool", Default: true, Description: "Select as active target"},
			{Name: "dry-run", Type: "bool", Description: "Validate and preview"},
		},
		run: runDevices,
	},
	{
		Name: "devices.select", Summary: "Select the active target device and connect", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args:   []argSpec{{Name: "target", Required: true, Description: "device id, MAC or name"}},
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without connecting"}},
		run:    runDevices,
	},
	{
		Name: "devices.delete", Aliases: []string{"rm", "unregister"}, Summary: "Unregister a target device (destructive)", Tier: "destructive", Mutating: true, Idempotent: true, DryRun: true,
		Args: []argSpec{{Name: "target", Required: true, Description: "device id, MAC or name"}},
		Params: []paramSpec{
			{Name: "yes", Aliases: []string{"y", "force"}, Type: "bool", Description: "Confirm destructive delete"},
			{Name: "dry-run", Type: "bool", Description: "Preview without deleting"},
		},
		run: runDevices,
	},
	{
		Name: "logs", Summary: "Read recent GhostHID logcat lines from the phone", Tier: "read",
		Params:   []paramSpec{{Name: "lines", Aliases: []string{"n"}, Type: "int", Default: 40, Description: "Number of lines"}},
		Examples: []string{"ghid logs --lines 100"},
		run:      runLogs,
	},
	{
		Name: "filelog", Summary: "Read the persistent gateway.log from the phone", Tier: "read",
		run: runFileLog,
	},
	{
		Name: "setup", Summary: "Install/start the Android app, grant permissions and refresh cache", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args:   []argSpec{{Name: "target", Description: "optional target MAC to connect"}},
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without touching the phone"}},
		run:    runSetup,
	},
	{
		Name: "install-apk", Summary: "Install the release APK from GitHub or a local path", Tier: "write", Mutating: true, Idempotent: true, DryRun: true,
		Args:   []argSpec{{Name: "path", Description: "optional local APK path"}},
		Params: []paramSpec{{Name: "dry-run", Type: "bool", Description: "Preview without installing"}},
		run:    runInstallApk,
	},
	{
		Name: "install-bin", Summary: "Symlink ghid into ~/.local/bin and install the man page", Tier: "write",
		run: runInstallBin,
	},
	{
		Name: "uninstall-bin", Summary: "Remove the ghid symlink and man page", Tier: "write",
		run: runUninstallBin,
	},
	{
		Name: "man", Summary: "Open the ghid manual page", Tier: "read",
		run: runMan,
	},
}

var commands []*commandSpec

func init() { commands = commandTable }

func findSpec(name string) *commandSpec {
	for _, spec := range commands {
		if spec.Name == name {
			return spec
		}
		for _, alias := range spec.Aliases {
			if alias == name {
				return spec
			}
		}
	}
	return nil
}

func resolveCommand(args []string) (*commandSpec, []string, bool) {
	first := args[0]
	if group, isGroup := groupAliases[first]; isGroup {
		rest := args[1:]
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			sub := rest[0]
			candidate := findSpec(group + "." + sub)
			if candidate == nil {
				for _, spec := range commands {
					if strings.HasPrefix(spec.Name, group+".") {
						for _, alias := range spec.Aliases {
							if alias == sub {
								candidate = spec
								break
							}
						}
					}
				}
			}
			if candidate != nil {
				return candidate, rest[1:], true
			}
			return nil, nil, false
		}
		// `ghid combos` with no subcommand (or --help) lists.
		if len(rest) > 0 && (rest[0] == "--help" || rest[0] == "-h") {
			if spec := findSpec(group + ".list"); spec != nil {
				return spec, rest, true
			}
		}
		if spec := findSpec(group + ".list"); spec != nil {
			return spec, rest, true
		}
	}
	if spec := findSpec(first); spec != nil {
		return spec, args[1:], true
	}
	return nil, nil, false
}

func parseInvocation(spec *commandSpec, args []string) (*invocation, error) {
	inv := &invocation{
		Spec:  spec,
		Flags: map[string]any{},
		Set:   map[string]bool{},
	}
	for _, p := range spec.Params {
		switch p.Type {
		case "bool":
			inv.Flags[p.Name] = boolDefault(p.Default)
		case "int":
			inv.Flags[p.Name] = intDefault(p.Default)
		case "string_array":
			inv.Flags[p.Name] = []string{}
		default:
			if s, ok := p.Default.(string); ok {
				inv.Flags[p.Name] = s
			}
		}
	}
	literal := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if literal {
			inv.Args = append(inv.Args, arg)
			continue
		}
		if arg == "--" {
			literal = true
			continue
		}
		if arg == "--help" || arg == "-h" {
			inv.Help = true
			continue
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			inv.Args = append(inv.Args, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		inlineVal := ""
		hasInline := false
		if idx := strings.Index(name, "="); idx != -1 {
			inlineVal = name[idx+1:]
			name = name[:idx]
			hasInline = true
		}
		param := lookupParam(spec, name)
		if param == nil {
			return nil, fmt.Errorf("unknown flag %q for %s", arg, spec.Name)
		}
		if param.Type == "bool" {
			val := true
			if hasInline {
				switch strings.ToLower(inlineVal) {
				case "true", "1", "yes":
					val = true
				case "false", "0", "no":
					val = false
				default:
					return nil, fmt.Errorf("flag --%s expects true or false", param.Name)
				}
			}
			inv.Flags[param.Name] = val
			inv.Set[param.Name] = true
			continue
		}
		val := inlineVal
		if !hasInline {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag --%s requires a value", param.Name)
			}
			i++
			val = args[i]
		}
		switch param.Type {
		case "int":
			n := 0
			if _, err := fmt.Sscanf(val, "%d", &n); err != nil {
				return nil, fmt.Errorf("flag --%s expects an integer, got %q", param.Name, val)
			}
			inv.Flags[param.Name] = n
		case "string_array":
			cur := inv.list(param.Name)
			inv.Flags[param.Name] = append(cur, val)
		default:
			inv.Flags[param.Name] = val
		}
		inv.Set[param.Name] = true
	}
	for _, p := range spec.Params {
		if p.Required && !inv.Set[p.Name] {
			return nil, fmt.Errorf("missing required flag --%s", p.Name)
		}
	}
	requiredArgs := 0
	for _, a := range spec.Args {
		if a.Required {
			requiredArgs++
		}
	}
	if len(inv.Args) < requiredArgs {
		return nil, fmt.Errorf("%s requires %d argument(s), got %d", spec.Name, requiredArgs, len(inv.Args))
	}
	return inv, nil
}

func lookupParam(spec *commandSpec, name string) *paramSpec {
	for i := range spec.Params {
		p := &spec.Params[i]
		if p.Name == name {
			return p
		}
		for _, alias := range p.Aliases {
			if alias == name {
				return p
			}
		}
	}
	return nil
}

func boolDefault(v any) bool {
	b, _ := v.(bool)
	return b
}

func intDefault(v any) int {
	n, _ := v.(int)
	return n
}

// --- schema and help rendering ---

func (a *App) schemaForSpec(spec *commandSpec) map[string]any {
	params := make([]paramSpec, 0, len(spec.Params))
	for _, p := range spec.Params {
		params = append(params, p)
	}
	args := spec.Args
	if args == nil {
		args = []argSpec{}
	}
	examples := spec.Examples
	if examples == nil {
		examples = []string{}
	}
	aliases := spec.Aliases
	if aliases == nil {
		aliases = []string{}
	}
	return map[string]any{
		"name":       spec.Name,
		"aliases":    aliases,
		"summary":    spec.Summary,
		"tier":       spec.Tier,
		"mutating":   spec.Mutating,
		"idempotent": spec.Idempotent,
		"dry_run":    spec.DryRun,
		"args":       args,
		"params":     params,
		"examples":   examples,
	}
}

func (a *App) fullSchema() map[string]any {
	specs := make([]map[string]any, 0, len(commands))
	for _, spec := range commands {
		specs = append(specs, a.schemaForSpec(spec))
	}
	return map[string]any{
		"schema_version": SchemaVersion,
		"cli_version":    a.Version,
		"envelope": map[string]any{
			"success": map[string]any{"ok": true, "data": "any", "meta": map[string]any{"schema_version": "string", "cli_version": "string", "request_id": "string", "latency_ms": "integer"}},
			"failure": map[string]any{"ok": false, "error": map[string]any{"code": "string", "message": "string", "retryable": "boolean"}, "meta": "same as success"},
		},
		"exit_codes": map[string]string{
			"0": "success",
			"1": "runtime error or state not ready",
			"2": "transport error (ADB/device unavailable or unauthorized)",
			"3": "validation, usage or confirmation required",
		},
		"format": map[string]any{
			"default": "json when stdout is not a TTY, table on a TTY",
			"flags":   []string{"--json", "--format json|table"},
			"env":     []string{"GHID_FORMAT=json|table", "GHID_SERIAL", "NO_COLOR"},
		},
		"idempotency": map[string]any{
			"flag":  "--idempotency-key <key>",
			"scope": "mutating commands; replays the original response for 10 minutes",
		},
		"source_of_truth": "Android app library (combos + payloads); CLI keeps a read-only cache at ~/.config/ghid/cache",
		"commands":        specs,
		"next":            []string{"ghid schema grammar", "ghid schema <command>"},
	}
}

func (a *App) printHelp() {
	fmt.Fprint(a.Stdout, `GhostHID ghid - Android Bluetooth HID executor and interface

Usage:
  ghid [global options] <command> [options] [args]
  ghid                         interactive dashboard on a TTY

The Android app is the only source of truth for saved combos and payloads.
The CLI executes saved combos, runs ad-hoc sequences, and writes changes to the app.

Resources (ghid help <resource> lists actions and flags):
  combos | payloads | devices

Read:
  status                       Gateway, HID link and cache status
  doctor                       Health checks
  combos list|show             Saved combos (cached mirror)
  payloads list|show           Payload metadata (secure values stay on phone)
  schema [command|grammar]     Machine-readable CLI contract
  devices list|scan            Target device config and bonded devices
  logs | filelog | man

Write (send / save on the phone):
  run <name>                   Execute a saved combo
  exec <sequence>              Execute an ad-hoc sequence without saving
  save <name> <sequence>       Create or update a combo in the Android app
  payloads set <name> ...      Save a payload in the Android app
  login | lock | sleep         Saved Login combo / lock / sleep
  quick | raw | click | mouse
  sync                         Refresh local cache from the Android app
  setup | install-apk | start | stop | restart | connect | disconnect

Destructive (need --yes):
  combos delete | payloads delete | devices delete | unpair

Global options:
  --json, --format json|table  Output mode (default: JSON when not a TTY)
  --serial, -s <serial>        Android device serial
  --idempotency-key <key>      Safe retry for mutating commands
  --help, -h                   Command help; --version, -v

Exit codes: 0 ok, 1 runtime, 2 transport, 3 validation/confirmation.
`)
}

func (a *App) printCommandHelp(spec *commandSpec) {
	fmt.Fprintf(a.Stdout, "ghid %s\n%s\n\nTier: %s", spec.Name, spec.Summary, spec.Tier)
	if spec.DryRun {
		fmt.Fprint(a.Stdout, " | supports --dry-run")
	}
	if spec.Idempotent {
		fmt.Fprint(a.Stdout, " | supports --idempotency-key")
	}
	fmt.Fprintln(a.Stdout)
	usage := "Usage: ghid " + strings.ReplaceAll(spec.Name, ".", " ")
	for _, arg := range spec.Args {
		if arg.Required {
			usage += " <" + arg.Name + ">"
		} else {
			usage += " [" + arg.Name + "]"
		}
	}
	if len(spec.Params) > 0 {
		usage += " [options]"
	}
	fmt.Fprintf(a.Stdout, "\n%s\n", usage)
	if len(spec.Args) > 0 {
		fmt.Fprintln(a.Stdout, "\nArguments:")
		for _, arg := range spec.Args {
			fmt.Fprintf(a.Stdout, "  %-16s %s\n", arg.Name, arg.Description)
		}
	}
	if len(spec.Params) > 0 {
		fmt.Fprintln(a.Stdout, "\nOptions:")
		for _, p := range spec.Params {
			name := "--" + p.Name
			if len(p.Aliases) > 0 {
				name += ", -" + strings.Join(p.Aliases, ", -")
			}
			extra := p.Type
			if p.Default != nil {
				extra += fmt.Sprintf(" (default %v)", p.Default)
			}
			fmt.Fprintf(a.Stdout, "  %-24s %-8s %s\n", name, extra, p.Description)
		}
	}
	if len(spec.Examples) > 0 {
		fmt.Fprintln(a.Stdout, "\nExamples:")
		for _, ex := range spec.Examples {
			fmt.Fprintf(a.Stdout, "  %s\n", ex)
		}
	}
	// List sibling group actions.
	if idx := strings.Index(spec.Name, "."); idx != -1 {
		group := spec.Name[:idx]
		var siblings []string
		for _, other := range commands {
			if strings.HasPrefix(other.Name, group+".") {
				siblings = append(siblings, other.Name)
			}
		}
		sort.Strings(siblings)
		fmt.Fprintf(a.Stdout, "\nGroup %s actions: %s\n", group, strings.Join(siblings, ", "))
	}
}

func paramLabel(p paramSpec) string {
	name := "--" + p.Name
	if len(p.Aliases) > 0 {
		name += ", -" + strings.Join(p.Aliases, ", -")
	}
	if p.Type != "bool" {
		name += " <" + p.Type + ">"
	}
	if p.Required {
		name += " (required)"
	}
	if p.Default != nil {
		name += fmt.Sprintf(" (default %v)", p.Default)
	}
	return name
}

// printGroupHelp prints one resource group (combos, payloads, devices) from the
// schema registry: every action, its usage line, arguments, and flags.
func (a *App) printGroupHelp(group string, specs []*commandSpec) {
	fmt.Fprintf(a.Stdout, "GhostHID %s (%d actions)\n", group, len(specs))
	fmt.Fprintln(a.Stdout, "Actions and flags are generated from the command registry. Machine schema: ghid schema <action>")
	for _, spec := range specs {
		action := strings.TrimPrefix(spec.Name, group+".")
		aliases := ""
		if len(spec.Aliases) > 0 {
			aliases = " (aliases: " + strings.Join(spec.Aliases, ", ") + ")"
		}
		extra := ""
		if spec.DryRun {
			extra += " dry-run"
		}
		if spec.Idempotent {
			extra += " idempotent"
		}
		fmt.Fprintf(a.Stdout, "\n  %s%s [%s%s]\n", action, aliases, spec.Tier, extra)
		usage := "ghid " + group + " " + action
		for _, arg := range spec.Args {
			if arg.Required {
				usage += " <" + arg.Name + ">"
			} else {
				usage += " [" + arg.Name + "]"
			}
		}
		if len(spec.Params) > 0 {
			usage += " [options]"
		}
		fmt.Fprintf(a.Stdout, "    %s\n", usage)
		fmt.Fprintf(a.Stdout, "    %s\n", spec.Summary)
		for _, arg := range spec.Args {
			req := "optional"
			if arg.Required {
				req = "required"
			}
			fmt.Fprintf(a.Stdout, "      arg %-14s %s (%s)\n", arg.Name, arg.Description, req)
		}
		for _, param := range spec.Params {
			fmt.Fprintf(a.Stdout, "      %-28s %s\n", paramLabel(param), param.Description)
		}
	}
	fmt.Fprintln(a.Stdout, "\nGlobal options: --json, --format json|table, --serial/-s <serial>, --idempotency-key <key>, --help/-h")
	fmt.Fprintln(a.Stdout, "Next: ghid help <action> (for example: ghid help "+group+" "+strings.TrimPrefix(specs[0].Name, group+".")+")")
}

func writeHumanList(w io.Writer, header string, rows []string) {
	fmt.Fprintln(w, "\n"+header)
	for _, row := range rows {
		fmt.Fprintln(w, row)
	}
	fmt.Fprintln(w)
}
