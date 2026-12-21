package cli

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShubhamJ010/ghid-cli/internal/adb"
	"github.com/ShubhamJ010/ghid-cli/internal/cache"
	"github.com/ShubhamJ010/ghid-cli/internal/config"
	"github.com/ShubhamJ010/ghid-cli/internal/gateway"
	"github.com/ShubhamJ010/ghid-cli/internal/hid"
	"github.com/ShubhamJ010/ghid-cli/internal/library"
	"github.com/ShubhamJ010/ghid-cli/internal/tui"
)

const SchemaVersion = "2.0.0"

const (
	ExitOK         = 0
	ExitRuntime    = 1
	ExitTransport  = 2
	ExitValidation = 3
)

// App manages command line execution and dependency lifecycle.
type App struct {
	Version        string
	ConfigStore    *config.Store
	Cache          *cache.Store
	GatewayFactory func(serial string) (gateway.Controller, error)
	InteractiveFn  func(tui.Actions) error
	Stdout         io.Writer
	Stderr         io.Writer
	Stdin          io.Reader

	jsonMode  bool
	format    string
	serial    string
	idemKey   string
	requestID string
	start     time.Time
	stdinTTY  bool
	stdoutTTY bool
}

// NewApp creates a default production App.
func NewApp(version string) *App {
	return &App{
		Version:     version,
		ConfigStore: config.NewStore(""),
		Cache:       cache.NewStore(""),
		GatewayFactory: func(serial string) (gateway.Controller, error) {
			mgr, err := adb.NewManager(serial)
			if err != nil {
				return nil, err
			}
			if _, err := mgr.SelectDevice(); err != nil {
				return nil, err
			}
			return gateway.New(mgr), nil
		},
		InteractiveFn: tui.Run,
		Stdout:        os.Stdout,
		Stderr:        os.Stderr,
		Stdin:         os.Stdin,
	}
}

type invocation struct {
	Spec  *commandSpec
	Flags map[string]any
	Set   map[string]bool
	Args  []string
	Help  bool
}

func (i *invocation) str(name string) string {
	v, _ := i.Flags[name].(string)
	return v
}

func (i *invocation) boolean(name string) bool {
	v, _ := i.Flags[name].(bool)
	return v
}

func (i *invocation) intVal(name string) int {
	v, _ := i.Flags[name].(int)
	return v
}

func (i *invocation) list(name string) []string {
	v, _ := i.Flags[name].([]string)
	return v
}

func (i *invocation) has(name string) bool {
	return i.Set[name]
}

// Run parses arguments and executes the appropriate command, returning an exit code.
func (a *App) Run(args []string) int {
	a.start = time.Now()
	a.requestID = newRequestID()
	a.stdinTTY = fileIsTerminal(os.Stdin)
	a.stdoutTTY = fileIsTerminal(os.Stdout)

	args, errMsg := a.extractGlobalFlags(args)
	if errMsg != "" {
		a.setupFormat("")
		return a.fail("usage_error", errMsg, false, nil)
	}
	a.setupFormat(a.format)

	if len(args) == 0 {
		if a.stdinTTY && a.stdoutTTY {
			return a.runInteractive()
		}
		return a.fail("usage_error", "command required; run 'ghid help' or 'ghid schema'", false, nil)
	}

	if args[0] == "--version" || args[0] == "-v" || args[0] == "version" {
		return a.ok(map[string]any{"version": a.Version, "schema_version": SchemaVersion}, func() {
			fmt.Fprintf(a.Stdout, "GhostHID ghid %s\n", a.Version)
		})
	}
	if args[0] == "--help" || args[0] == "-h" {
		a.printHelp()
		return ExitOK
	}

	spec, rest, ok := resolveCommand(args)
	if !ok {
		return a.fail("unknown_command", fmt.Sprintf("unknown command %q; run 'ghid help'", args[0]), false, map[string]any{
			"next": []string{"ghid help", "ghid schema"},
		})
	}

	inv, parseErr := parseInvocation(spec, rest)
	if parseErr != nil {
		return a.fail("validation_error", parseErr.Error(), false, map[string]any{
			"command": spec.Name,
			"next":    []string{"ghid " + strings.ReplaceAll(spec.Name, ".", " ") + " --help"},
		})
	}
	if inv.Help {
		a.printCommandHelp(spec)
		return ExitOK
	}

	// Idempotent replay for mutating commands in agent mode.
	var ledger idemLedger
	hash := ""
	ledgerKey := ""
	if spec.Mutating && a.idemKey != "" {
		ledger = loadLedger(a.Cache.Dir)
		hash = hashArgs(spec.Name, args)
		ledgerKey = spec.Name + "|" + a.idemKey
		if entry, found := ledger[ledgerKey]; found && time.Since(entry.createdAt()) < 10*time.Minute {
			if entry.Hash != hash {
				return a.fail("idempotency_key_reuse", "idempotency key was already used with different arguments", false, map[string]any{
					"idempotency_key": a.idemKey,
				})
			}
			_, _ = io.WriteString(a.Stdout, entry.Stdout)
			return entry.Exit
		}
	}

	var capture bytes.Buffer
	origOut := a.Stdout
	if ledgerKey != "" {
		a.Stdout = io.MultiWriter(origOut, &capture)
	}
	code := spec.run(a, inv)
	if ledgerKey != "" {
		a.Stdout = origOut
		if code == ExitOK {
			ledger[ledgerKey] = idemEntry{
				Hash:      hash,
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
				Exit:      code,
				Stdout:    capture.String(),
			}
			saveLedger(a.Cache.Dir, ledger)
		}
	}
	return code
}

func (a *App) extractGlobalFlags(args []string) ([]string, string) {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--json":
			a.format = "json"
		case arg == "--format":
			if i+1 >= len(args) {
				return nil, "--format requires json or table"
			}
			i++
			a.format = args[i]
		case strings.HasPrefix(arg, "--format="):
			a.format = strings.TrimPrefix(arg, "--format=")
		case arg == "--serial" || arg == "-s":
			if i+1 >= len(args) {
				return nil, "--serial requires a device serial"
			}
			i++
			a.serial = args[i]
		case strings.HasPrefix(arg, "--serial="):
			a.serial = strings.TrimPrefix(arg, "--serial=")
		case arg == "--idempotency-key":
			if i+1 >= len(args) {
				return nil, "--idempotency-key requires a value"
			}
			i++
			a.idemKey = args[i]
		case strings.HasPrefix(arg, "--idempotency-key="):
			a.idemKey = strings.TrimPrefix(arg, "--idempotency-key=")
		default:
			out = append(out, arg)
		}
	}
	return out, ""
}

func (a *App) setupFormat(flagFormat string) {
	format := strings.ToLower(strings.TrimSpace(flagFormat))
	if format == "" {
		format = strings.ToLower(strings.TrimSpace(os.Getenv("GHID_FORMAT")))
	}
	switch format {
	case "json":
		a.jsonMode = true
	case "table", "text", "human":
		a.jsonMode = false
	case "":
		a.jsonMode = !a.stdoutTTY
	default:
		a.format = "json"
		a.jsonMode = true
	}
}

func (a *App) writeEnvelope(ok bool, data any, errObj any) {
	env := map[string]any{
		"ok": ok,
		"meta": map[string]any{
			"schema_version": SchemaVersion,
			"cli_version":    a.Version,
			"request_id":     a.requestID,
			"latency_ms":     time.Since(a.start).Milliseconds(),
		},
	}
	if ok {
		env["data"] = data
	} else {
		env["error"] = errObj
	}
	enc := json.NewEncoder(a.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(env)
}

func (a *App) ok(data any, human func()) int {
	if a.jsonMode {
		a.writeEnvelope(true, data, nil)
		return ExitOK
	}
	if human != nil {
		human()
	}
	return ExitOK
}

func (a *App) fail(code, message string, retryable bool, extra map[string]any) int {
	errObj := map[string]any{
		"code":      code,
		"message":   message,
		"retryable": retryable,
	}
	for k, v := range extra {
		errObj[k] = v
	}
	if a.jsonMode {
		a.writeEnvelope(false, nil, errObj)
	} else {
		fmt.Fprintf(a.Stderr, "Error [%s]: %s\n", code, message)
	}
	return ExitCodeFor(code)
}

// ExitCodeFor maps a stable error code to its documented exit class.
func ExitCodeFor(code string) int {
	switch code {
	case "validation_error", "usage_error", "confirmation_required", "coordinates_not_supported", "unknown_command", "unknown_subcommand":
		return ExitValidation
	case "adb_unavailable", "transport_error", "device_not_found", "unauthorized":
		return ExitTransport
	default:
		return ExitRuntime
	}
}

func newRequestID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

func fileIsTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// --- idempotency ledger ---

type idemEntry struct {
	Hash      string `json:"hash"`
	CreatedAt string `json:"created_at"`
	Exit      int    `json:"exit"`
	Stdout    string `json:"stdout"`
}

func (e idemEntry) createdAt() time.Time {
	t, _ := time.Parse(time.RFC3339, e.CreatedAt)
	return t
}

type idemLedger map[string]idemEntry

func loadLedger(dir string) idemLedger {
	ledger := idemLedger{}
	data, err := os.ReadFile(filepath.Join(dir, "idempotency.json"))
	if err == nil {
		_ = json.Unmarshal(data, &ledger)
	}
	return ledger
}

func saveLedger(dir string, ledger idemLedger) {
	now := time.Now()
	for key, entry := range ledger {
		if now.Sub(entry.createdAt()) > 10*time.Minute {
			delete(ledger, key)
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	data, err := json.Marshal(ledger)
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "idempotency.json"), data, 0600)
	}
}

func hashArgs(command string, args []string) string {
	h := sha256.Sum256([]byte(command + "\x00" + strings.Join(args, "\x00")))
	return hex.EncodeToString(h[:])
}

// --- library cache helpers ---

type librarySnapshot struct {
	Combos     []library.Combo
	Payloads   []library.Payload
	Source     string
	Meta       cache.Meta
	AgeSeconds int64
}

// readLibrary refreshes the CLI cache from the Android mirror when reachable
// and always falls back to the last cached snapshot.
func (a *App) readLibrary(serial string, offline bool) librarySnapshot {
	if !offline {
		if gw, err := a.GatewayFactory(serial); err == nil {
			if combosRaw, payloadsRaw, err := gw.LibraryMirror(); err == nil {
				device := ""
				if mgr := gw.Manager(); mgr != nil {
					device = mgr.Serial
				}
				if combos, payloads, err := a.Cache.SaveMirror(combosRaw, payloadsRaw, device); err == nil {
					snap := librarySnapshot{
						Combos:     combos,
						Payloads:   payloads,
						Source:     "android",
						Meta:       a.Cache.LoadMeta(),
						AgeSeconds: 0,
					}
					return snap
				}
			}
		}
	}
	combos, _ := a.Cache.LoadCombos()
	payloads, _ := a.Cache.LoadPayloads()
	return librarySnapshot{
		Combos:     combos,
		Payloads:   payloads,
		Source:     "cache",
		Meta:       a.Cache.LoadMeta(),
		AgeSeconds: a.Cache.AgeSeconds(),
	}
}

func (a *App) refreshCache(serial string) bool {
	snap := a.readLibrary(serial, false)
	return snap.Source == "android"
}

func (a *App) gateway(serial string) (gateway.Controller, int) {
	gw, err := a.GatewayFactory(serial)
	if err != nil {
		return nil, a.fail("transport_error", err.Error(), true, map[string]any{
			"hint": "Check USB/Wi-Fi ADB and accept the debugging prompt on the phone.",
		})
	}
	return gw, ExitOK
}

func (a *App) defaultOS(cfg config.Config) string {
	if dev := cfg.GetSelectedDevice(); dev != nil && strings.TrimSpace(dev.Platform) != "" {
		if normalized, err := library.NormalizeOS(dev.Platform); err == nil {
			return normalized
		}
	}
	return library.OSWindows
}

func (a *App) runInteractive() int {
	actions := tui.Actions{
		Status: func() adb.GatewayStatus {
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return adb.GatewayStatus{State: "OFFLINE", Target: "none", Address: "none", OS: "unknown"}
			}
			status, _ := gw.Status()
			return status
		},
		Combos: func() []library.Combo {
			return a.readLibrary(a.serial, true).Combos
		},
		Payloads: func() []library.Payload {
			return a.readLibrary(a.serial, true).Payloads
		},
		Send: func(sequence string) error {
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return err
			}
			return gw.Combo(sequence, nil)
		},
		Quick: func(text string) error {
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return err
			}
			return gw.Combo(text, nil)
		},
		SaveCombo: func(name, sequence, osName string) error {
			cleanName, err := library.ValidateName(name)
			if err != nil {
				return err
			}
			normalizedOS, err := library.NormalizeOS(osName)
			if err != nil {
				return err
			}
			sequence = strings.TrimSpace(sequence)
			if err := library.ValidateForOS(sequence, normalizedOS); err != nil {
				return err
			}
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return err
			}
			req := adb.ComboSaveRequest{Name: cleanName, Sequence: sequence, OS: normalizedOS, SetOS: true}
			if err := gw.SaveCombo(req); err != nil {
				return err
			}
			refreshed := a.readLibrary(a.serial, false)
			if refreshed.Source != "android" {
				return fmt.Errorf("combo %q sent, but cache refresh failed; press r to retry", cleanName)
			}
			if _, found := findCombo(refreshed.Combos, cleanName); !found {
				return fmt.Errorf("the Android app did not store combo %q; run 'ghid logs' for details", cleanName)
			}
			return nil
		},
		SavePayload: func(name, value, ptype string, secure bool) error {
			cleanName, err := library.ValidatePayloadName(name)
			if err != nil {
				return err
			}
			pType := strings.ToLower(strings.TrimSpace(ptype))
			if pType != "type" && pType != "raw" {
				return fmt.Errorf("unknown payload type %q (use type or raw)", pType)
			}
			if pType == "raw" && value != "" {
				clean := strings.TrimSpace(value)
				clean = strings.TrimPrefix(clean, "raw:")
				clean = strings.TrimPrefix(clean, "RAW:")
				clean = strings.ReplaceAll(clean, " ", "")
				if _, err := hid.ValidateRaw(clean); err != nil {
					return err
				}
				value = clean
			}
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return err
			}
			encoded := base64.StdEncoding.EncodeToString([]byte(value))
			if err := gw.SavePayload(cleanName, encoded, pType, secure); err != nil {
				return err
			}
			refreshed := a.readLibrary(a.serial, false)
			if refreshed.Source != "android" {
				return fmt.Errorf("payload {%s} sent, but cache refresh failed; press r to retry", strings.ToUpper(cleanName))
			}
			if _, found := library.FindPayload(refreshed.Payloads, cleanName); !found {
				return fmt.Errorf("the Android app did not store payload {%s}; run 'ghid logs' for details", strings.ToUpper(cleanName))
			}
			return nil
		},
		Refresh: func() error {
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return err
			}
			combosRaw, payloadsRaw, err := gw.LibraryMirror()
			if err != nil {
				return err
			}
			_, _, err = a.Cache.SaveMirror(combosRaw, payloadsRaw, gw.Manager().Serial)
			return err
		},
		SwitchTarget: func() (string, error) {
			cfg := a.ConfigStore.Load()
			if len(cfg.Devices) == 0 {
				return "", fmt.Errorf("no registered targets")
			}
			next := cfg.Devices[0]
			if cur := cfg.GetSelectedDevice(); cur != nil {
				for i, d := range cfg.Devices {
					if d.ID == cur.ID {
						next = cfg.Devices[(i+1)%len(cfg.Devices)]
						break
					}
				}
			}
			if !cfg.SelectDevice(next.ID) {
				return "", fmt.Errorf("target %q not found", next.Name)
			}
			gw, err := a.GatewayFactory(a.serial)
			if err != nil {
				return "", err
			}
			if err := gw.Connect(next.Address); err != nil {
				return "", err
			}
			return fmt.Sprintf("%s [%s]", next.Name, next.Address), nil
		},
		FallbackOS: func() string {
			return a.defaultOS(a.ConfigStore.Load())
		},
	}
	if a.InteractiveFn == nil {
		return ExitOK
	}
	if err := a.InteractiveFn(actions); err != nil {
		fmt.Fprintf(a.Stderr, "Interactive error: %v\n", err)
		return ExitRuntime
	}
	return ExitOK
}
