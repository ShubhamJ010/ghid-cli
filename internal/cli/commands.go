package cli

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ShubhamJ010/ghid-cli/internal/adb"
	"github.com/ShubhamJ010/ghid-cli/internal/config"
	"github.com/ShubhamJ010/ghid-cli/internal/gateway"
	"github.com/ShubhamJ010/ghid-cli/internal/hid"
	"github.com/ShubhamJ010/ghid-cli/internal/library"
)

var macAddressPattern = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}$`)

func isMAC(s string) bool { return macAddressPattern.MatchString(strings.TrimSpace(s)) }

func serialOf(gw gateway.Controller) string {
	if mgr := gw.Manager(); mgr != nil {
		return mgr.Serial
	}
	return ""
}

// --- status / doctor / schema / sync ---

func runStatus(a *App, inv *invocation) int {
	cfg := a.ConfigStore.Load()
	status := adb.GatewayStatus{Registered: false, Connected: false, State: "OFFLINE", Target: "none", Address: "none", OS: "unknown", Updated: "none"}
	adbConnected := false
	gatewaySerial := ""
	statusErr := ""
	if gw, err := a.GatewayFactory(a.serial); err != nil {
		statusErr = err.Error()
	} else {
		adbConnected = true
		gatewaySerial = serialOf(gw)
		if s, err := gw.Status(); err != nil {
			statusErr = err.Error()
		} else {
			status = s
		}
	}
	if status.State == "" {
		status.State = "OFFLINE"
	}
	if status.Target == "" {
		status.Target = "none"
	}
	if status.Address == "" {
		status.Address = "none"
	}
	if status.Updated == "" {
		status.Updated = "none"
	}
	osName, osSource := resolveStatusOS(cfg, status)
	canSend := adbConnected && status.Connected
	cacheMeta := a.Cache.LoadMeta()
	combos, _ := a.Cache.LoadCombos()
	payloads, _ := a.Cache.LoadPayloads()

	out := map[string]any{
		"registered":      status.Registered,
		"connected":       status.Connected,
		"state":           status.State,
		"target":          status.Target,
		"address":         status.Address,
		"os":              osName,
		"os_source":       osSource,
		"updated":         status.Updated,
		"can_send":        canSend,
		"secure_payloads": "device_only",
		"source_of_truth": "android_app",
		"gateway": map[string]any{
			"adb_connected": adbConnected,
			"serial":        gatewaySerial,
		},
		"hid_link": map[string]any{
			"registered": status.Registered,
			"connected":  status.Connected,
			"state":      status.State,
			"target":     status.Target,
			"address":    status.Address,
		},
		"cache": map[string]any{
			"synced_at":     cacheMeta.SyncedAt,
			"device_serial": cacheMeta.DeviceSerial,
			"age_seconds":   a.Cache.AgeSeconds(),
			"combos":        len(combos),
			"payloads":      len(payloads),
		},
	}
	if status.OSConfidence != "" {
		out["os_confidence"] = status.OSConfidence
	}
	if status.DetectionMethod != "" {
		out["detection_method"] = status.DetectionMethod
	}
	if statusErr != "" {
		out["error"] = statusErr
	}

	if !status.Connected {
		if a.jsonMode {
			a.writeEnvelope(false, nil, map[string]any{
				"code":      "hid_link_disconnected",
				"message":   "HID link is not connected; run 'ghid connect'",
				"retryable": true,
				"context":   out,
			})
			return ExitRuntime
		}
		printHumanStatus(a, cfg, status, adbConnected, gatewaySerial, osName, osSource, canSend)
		return ExitRuntime
	}
	return a.ok(out, func() {
		printHumanStatus(a, cfg, status, adbConnected, gatewaySerial, osName, osSource, canSend)
	})
}

func resolveStatusOS(cfg config.Config, status adb.GatewayStatus) (string, string) {
	fingerprinted := strings.ToLower(strings.TrimSpace(status.OS))
	if fingerprinted != "" && fingerprinted != "unknown" {
		return fingerprinted, "hid_fingerprint"
	}
	if dev := cfg.GetSelectedDevice(); dev != nil && strings.TrimSpace(dev.Platform) != "" {
		if normalized, err := library.NormalizeOS(dev.Platform); err == nil {
			return normalized, "selected_device"
		}
	}
	return "unknown", "none"
}

func printHumanStatus(a *App, cfg config.Config, status adb.GatewayStatus, adbConnected bool, serial, osName, osSource string, canSend bool) {
	fmt.Fprintln(a.Stdout, "\n=== GhostHID Gateway Status ===")
	fmt.Fprintf(a.Stdout, "  ADB gateway:  %v (%s)\n", adbConnected, serial)
	fmt.Fprintf(a.Stdout, "  HID link:     %s (registered=%v)\n", status.State, status.Registered)
	fmt.Fprintf(a.Stdout, "  Target:       %s (%s)\n", status.Target, status.Address)
	fmt.Fprintf(a.Stdout, "  Target OS:    %s [%s]\n", library.OSLabel(osName), osSource)
	if dev := cfg.GetSelectedDevice(); dev != nil {
		fmt.Fprintf(a.Stdout, "  Selected:     %s [%s] (%s)\n", dev.Name, dev.Address, dev.Platform)
	}
	fmt.Fprintf(a.Stdout, "  Can send:     %v\n", canSend)
	fmt.Fprintln(a.Stdout, "  Secure:       payload values are device-only (Android Keystore)")
	fmt.Fprintf(a.Stdout, "  Source:       Android app library (cache synced %s)\n\n", a.Cache.LoadMeta().SyncedAt)
}

func runDoctor(a *App, inv *invocation) int {
	cfg := a.ConfigStore.Load()
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	report, err := gw.Doctor(a.Version, cfg)
	if err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	combos, _ := a.Cache.LoadCombos()
	payloads, _ := a.Cache.LoadPayloads()
	meta := a.Cache.LoadMeta()
	out := map[string]any{
		"version":            report.Version,
		"adb_path":           report.AdbPath,
		"adb_available":      report.AdbAvailable,
		"device_connected":   report.DeviceConnected,
		"device_model":       report.DeviceModel,
		"device_name":        report.DeviceName,
		"device_serial":      report.DeviceSerial,
		"apk_installed":      report.ApkInstalled,
		"bluetooth_on":       report.BluetoothOn,
		"gateway_registered": report.GatewayRegistered,
		"gateway_connected":  report.GatewayConnected,
		"target_laptop":      report.TargetLaptop,
		"target_address":     report.TargetAddress,
		"selected_device":    report.SelectedDevice,
		"registered_devices": report.RegisteredDevices,
		"checks":             report.Checks,
		"library_cache": map[string]any{
			"combos":    len(combos),
			"payloads":  len(payloads),
			"synced_at": meta.SyncedAt,
		},
	}
	return a.ok(out, func() {
		fmt.Fprintln(a.Stdout, "\n=== GhostHID Doctor Health Check ===")
		for _, chk := range report.Checks {
			mark := "✖"
			if chk.Pass {
				mark = "✔"
			}
			fmt.Fprintf(a.Stdout, "  %s %-28s %s\n", mark, chk.Name, chk.Detail)
		}
		fmt.Fprintf(a.Stdout, "  ✔ %-28s %d combos, %d payloads (synced %s)\n", "Library Cache", len(combos), len(payloads), meta.SyncedAt)
		if report.GatewayConnected {
			fmt.Fprintln(a.Stdout, "\nAll systems operational.")
		} else {
			fmt.Fprintln(a.Stdout, "\nHID link is not connected. Run 'ghid connect'.")
		}
	})
}

func runSchema(a *App, inv *invocation) int {
	target := strings.TrimSpace(strings.Join(inv.Args, " "))
	if target == "" {
		schema := a.fullSchema()
		return a.ok(schema, func() {
			fmt.Fprintln(a.Stdout, "\nGhostHID CLI Schema", SchemaVersion)
			for _, spec := range commands {
				fmt.Fprintf(a.Stdout, "  %-16s [%-11s] %s\n", spec.Name, spec.Tier, spec.Summary)
			}
			fmt.Fprintln(a.Stdout, "\nMachine output: run without a TTY or with --json / --format json")
		})
	}
	if strings.EqualFold(target, "grammar") {
		catalog := hid.Catalog()
		out := map[string]any{
			"keys":               catalog.Keys,
			"modifiers":          catalog.Modifiers,
			"consumer":           catalog.Consumer,
			"mac_aliases":        catalog.MacAliases,
			"mouse_actions":      catalog.MouseActions,
			"fkey_range":         catalog.FKeyRange,
			"aliases":            catalog.Aliases,
			"payload_convention": catalog.PayloadConvention,
			"notes":              catalog.Notes,
			"os_tags":            library.OSTokens(),
			"default_os":         library.OSWindows,
			"grammar":            "Plain text outside braces is typed. {...} evaluates delays ({500ms}), chords ({mod+s}), keys ({Tab}), consumer keys ({VolumeUp}), raw reports ({02}), or payloads ({NAME}). Literal { is escaped as {{.",
			"example":            "user{Tab}{PASSWORD}{Enter}{500ms}{mod+s}",
		}
		return a.ok(out, func() {
			fmt.Fprintf(a.Stdout, "\nSequence grammar: %s\nExample: %s\nOS tags: %s\nF-keys: %s\n",
				out["grammar"], out["example"], strings.Join(library.OSTokens(), ", "), catalog.FKeyRange)
		})
	}
	fields := strings.Fields(target)
	spec, rest, ok := resolveCommand(fields)
	if !ok || len(rest) > 0 {
		return a.fail("unknown_command", fmt.Sprintf("unknown schema target %q", target), false, map[string]any{
			"next": []string{"ghid schema", "ghid schema grammar"},
		})
	}
	return a.ok(a.schemaForSpec(spec), func() {
		a.printCommandHelp(spec)
	})
}

func runHelp(a *App, inv *invocation) int {
	if len(inv.Args) == 0 {
		a.printHelp()
		return ExitOK
	}
	fields := strings.Fields(strings.Join(inv.Args, " "))
	if len(fields) == 1 {
		if group, isGroup := groupAliases[fields[0]]; isGroup {
			specs := make([]*commandSpec, 0, 4)
			for _, spec := range commands {
				if strings.HasPrefix(spec.Name, group+".") {
					specs = append(specs, spec)
				}
			}
			a.printGroupHelp(group, specs)
			return ExitOK
		}
	}
	spec, rest, ok := resolveCommand(fields)
	if !ok || len(rest) > 0 {
		return a.fail("unknown_command", fmt.Sprintf("unknown command %q", strings.Join(inv.Args, " ")), false, nil)
	}
	a.printCommandHelp(spec)
	return ExitOK
}

func runSync(a *App, inv *invocation) int {
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "refreshed": false, "direction": "android_to_cache"}, func() {
			fmt.Fprintln(a.Stdout, "DRY RUN · would refresh the local cache from the Android app")
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	combosRaw, payloadsRaw, err := gw.LibraryMirror()
	if err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	device := serialOf(gw)
	combos, payloads, err := a.Cache.SaveMirror(combosRaw, payloadsRaw, device)
	if err != nil {
		return a.fail("cache_error", err.Error(), true, nil)
	}
	meta := a.Cache.LoadMeta()
	out := map[string]any{
		"status":    "synced",
		"direction": "android_to_cache",
		"device":    device,
		"combos":    len(combos),
		"payloads":  len(payloads),
		"synced_at": meta.SyncedAt,
	}
	return a.ok(out, func() {
		fmt.Fprintf(a.Stdout, "\nSynced cache from Android (%s): %d combos, %d payloads\n", device, len(combos), len(payloads))
		fmt.Fprintln(a.Stdout, "Secure payload values stay on the phone.")
	})
}

// --- combo execution and saving ---

func parseOverrides(items []string) (map[string]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(items))
	for _, item := range items {
		idx := strings.Index(item, "=")
		if idx <= 0 {
			return nil, fmt.Errorf("--set expects NAME=VALUE, got %q", item)
		}
		name, err := library.ValidatePayloadName(item[:idx])
		if err != nil {
			return nil, err
		}
		value := item[idx+1:]
		if value == "" {
			return nil, fmt.Errorf("--set %s has an empty value", name)
		}
		out[name] = value
	}
	return out, nil
}

func overrideKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

type payloadRefSummary struct {
	Name          string `json:"name"`
	InCache       bool   `json:"in_cache"`
	Secure        bool   `json:"secure"`
	Type          string `json:"type,omitempty"`
	ValueLocation string `json:"value_location,omitempty"`
}

type resolvedStep struct {
	Type            string `json:"type"`
	Token           string `json:"token,omitempty"`
	Modifier        byte   `json:"modifier,omitempty"`
	Keycode         byte   `json:"keycode,omitempty"`
	ReportHex       string `json:"report_hex,omitempty"`
	RawHex          string `json:"raw_hex,omitempty"`
	ReportID        int    `json:"report_id,omitempty"`
	Text            string `json:"text,omitempty"`
	Mouse           string `json:"mouse,omitempty"`
	Payload         string `json:"payload,omitempty"`
	PayloadType     string `json:"payload_type,omitempty"`
	PayloadSecure   bool   `json:"payload_secure,omitempty"`
	PayloadPresent  bool   `json:"payload_present,omitempty"`
	ResolvedOnPhone bool   `json:"resolved_on_phone,omitempty"`
	ValuePreview    string `json:"value_preview,omitempty"`
	DelayMS         int64  `json:"delay_ms,omitempty"`
	HoldMS          int64  `json:"hold_ms,omitempty"`
}

func resolveSteps(sequence, osName string, payloads []library.Payload) ([]resolvedStep, bool, string) {
	steps, err := hid.ParseSequenceForOS(sequence, osName)
	if err != nil {
		return nil, false, err.Error()
	}
	resolved := make([]resolvedStep, 0, len(steps))
	for _, step := range steps {
		out := resolvedStep{DelayMS: step.Delay.Milliseconds(), HoldMS: step.Hold.Milliseconds()}
		switch {
		case step.Payload != "":
			out.Type = "payload"
			out.Payload = step.Payload
			payload, ok := library.FindPayload(payloads, step.Payload)
			if !ok {
				out.ResolvedOnPhone = true
				out.ValuePreview = "(resolved on phone)"
				break
			}
			out.PayloadPresent = true
			out.PayloadType = payload.EffectiveType()
			out.PayloadSecure = payload.Secure
			if payload.Secure {
				out.ValuePreview = "•••••••• (device only)"
				break
			}
			cleanVal := strings.TrimSpace(payload.Value)
			if cleanVal == "" {
				out.ValuePreview = "(empty)"
				break
			}
			isExplicitRaw := strings.HasPrefix(strings.ToLower(cleanVal), "raw:")
			if payload.EffectiveType() == "raw" || isExplicitRaw {
				rawHex := cleanVal
				if isExplicitRaw {
					rawHex = strings.TrimSpace(cleanVal[4:])
				}
				rawHex = strings.ReplaceAll(rawHex, " ", "")
				if rawBytes, rawErr := hid.ValidateRaw(rawHex); rawErr == nil {
					out.Type = "raw"
					out.ReportID, _ = hid.ReportIDForLength(len(rawBytes))
					out.RawHex = rawHex
					out.ValuePreview = rawHex
				} else {
					out.Type = "raw"
					out.ValuePreview = fmt.Sprintf("(invalid raw hex: %v)", rawErr)
				}
			} else {
				out.Type = "text"
				out.Text = cleanVal
				out.ValuePreview = cleanVal
			}
		case step.Text != "":
			out.Type = "text"
			out.Text = step.Text
			out.ValuePreview = step.Text
		case step.Raw != "":
			out.Type = "raw"
			out.RawHex = step.Raw
			if rawBytes, rawErr := hid.ValidateRaw(step.Raw); rawErr == nil {
				out.ReportID, _ = hid.ReportIDForLength(len(rawBytes))
			}
		case step.Mouse != nil:
			out.Type = "mouse"
			out.Mouse = step.Mouse.Name
			out.ReportID = hid.ReportIDMouse
		case step.Delay > 0 && step.Combo != "" && step.Modifier == 0 && step.KeyCode == 0:
			out.Type = "delay"
		default:
			out.Type = "keyboard"
			out.Token = hid.NormalizeComboForAndroid(step.Combo)
			out.Modifier = step.Modifier
			out.Keycode = step.KeyCode
			out.ReportHex = hid.NewKeyReport(step.Modifier, step.KeyCode).HexString()
		}
		resolved = append(resolved, out)
	}
	return resolved, true, ""
}

func payloadRefs(sequence string, payloads []library.Payload) []payloadRefSummary {
	names := hid.ExtractPayloads(sequence)
	refs := make([]payloadRefSummary, 0, len(names))
	for _, name := range names {
		ref := payloadRefSummary{Name: name}
		if p, ok := library.FindPayload(payloads, name); ok {
			ref.InCache = true
			ref.Secure = p.Secure
			ref.Type = p.EffectiveType()
			if p.Secure {
				ref.ValueLocation = "android_keystore"
			} else {
				ref.ValueLocation = "android_internal_storage"
			}
		}
		refs = append(refs, ref)
	}
	return refs
}

func printDryRun(a *App, name, sequence, osName string, steps []resolvedStep) {
	fmt.Fprintln(a.Stdout, "\nDRY RUN · nothing dispatched")
	if name != "" {
		fmt.Fprintf(a.Stdout, "  Combo:     %s\n", name)
	}
	fmt.Fprintf(a.Stdout, "  Sequence:  %s\n", sequence)
	fmt.Fprintf(a.Stdout, "  Target OS: %s\n", osName)
	fmt.Fprintln(a.Stdout, "  Steps:")
	for i, step := range steps {
		desc := step.ValuePreview
		if step.Type == "keyboard" {
			desc = fmt.Sprintf("{%s} report=%s", step.Token, step.ReportHex)
		} else if step.Type == "delay" {
			desc = fmt.Sprintf("%dms", step.DelayMS)
		} else if step.Type == "mouse" {
			desc = step.Mouse
		} else if step.Type == "raw" && step.RawHex == "" {
			desc = "raw (device only)"
		}
		fmt.Fprintf(a.Stdout, "    %2d. %-9s %s\n", i+1, step.Type, desc)
	}
	fmt.Fprintln(a.Stdout)
}

func findCombo(combos []library.Combo, name string) (library.Combo, bool) {
	clean := strings.TrimSpace(name)
	for _, c := range combos {
		if strings.EqualFold(c.Name, clean) {
			return c, true
		}
	}
	return library.Combo{}, false
}

func runSavedCombo(a *App, inv *invocation) int {
	name := strings.TrimSpace(strings.Join(inv.Args, " "))
	cleanName, err := library.ValidateName(name)
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "name"})
	}
	overrides, err := parseOverrides(inv.list("set"))
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "set"})
	}
	snap := a.readLibrary(a.serial, false)
	combo, ok := findCombo(snap.Combos, cleanName)
	if !ok {
		return a.fail("not_found", fmt.Sprintf("no saved combo named %q", cleanName), false, map[string]any{
			"next": []string{"ghid combos list", "ghid save \"" + cleanName + "\" \"<sequence>\""},
		})
	}
	osName := library.NormalizeOSDefault(combo.OS)
	if inv.boolean("dry-run") {
		steps, valid, errMsg := resolveSteps(combo.Sequence, osName, snap.Payloads)
		if !valid {
			return a.fail("validation_error", errMsg, false, map[string]any{"field": "sequence", "sequence": combo.Sequence})
		}
		out := map[string]any{
			"dry_run":      true,
			"dispatched":   false,
			"kind":         "saved",
			"name":         combo.Name,
			"sequence":     combo.Sequence,
			"os":           osName,
			"steps":        steps,
			"payloads":     hid.ExtractPayloads(combo.Sequence),
			"payload_refs": payloadRefs(combo.Sequence, snap.Payloads),
			"source":       snap.Source,
			"synced_at":    snap.Meta.SyncedAt,
		}
		return a.ok(out, func() { printDryRun(a, combo.Name, combo.Sequence, osName, steps) })
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Combo(combo.Name, overrides); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	out := map[string]any{
		"status":     "sent",
		"kind":       "saved",
		"name":       combo.Name,
		"sequence":   combo.Sequence,
		"os":         osName,
		"dispatched": true,
		"device":     serialOf(gw),
	}
	if len(overrides) > 0 {
		out["overrides"] = overrideKeys(overrides)
	}
	return a.ok(out, func() {
		fmt.Fprintf(a.Stdout, "Sent saved combo %q: %s\n", combo.Name, combo.Sequence)
	})
}

func runAdHocCombo(a *App, inv *invocation) int {
	sequence := strings.TrimSpace(strings.Join(inv.Args, " "))
	cfg := a.ConfigStore.Load()
	osName := a.defaultOS(cfg)
	if inv.has("os") {
		normalized, err := library.NormalizeOS(inv.str("os"))
		if err != nil {
			return a.fail("validation_error", err.Error(), false, map[string]any{"field": "os"})
		}
		osName = normalized
	}
	if err := library.ValidateForOS(sequence, osName); err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "sequence", "sequence": sequence, "os": osName})
	}
	overrides, err := parseOverrides(inv.list("set"))
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "set"})
	}
	snap := a.readLibrary(a.serial, false)
	steps, _, _ := resolveSteps(sequence, osName, snap.Payloads)
	if inv.boolean("dry-run") {
		out := map[string]any{
			"dry_run":      true,
			"dispatched":   false,
			"kind":         "ad_hoc",
			"sequence":     sequence,
			"os":           osName,
			"steps":        steps,
			"payloads":     hid.ExtractPayloads(sequence),
			"payload_refs": payloadRefs(sequence, snap.Payloads),
			"source":       snap.Source,
			"synced_at":    snap.Meta.SyncedAt,
		}
		return a.ok(out, func() { printDryRun(a, "", sequence, osName, steps) })
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Combo(sequence, overrides); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	out := map[string]any{
		"status":     "sent",
		"kind":       "ad_hoc",
		"sequence":   sequence,
		"os":         osName,
		"dispatched": true,
		"saved":      false,
		"device":     serialOf(gw),
	}
	if len(overrides) > 0 {
		out["overrides"] = overrideKeys(overrides)
	}
	return a.ok(out, func() { fmt.Fprintf(a.Stdout, "Sent ad-hoc sequence: %s\n", sequence) })
}

func runSaveCombo(a *App, inv *invocation) int {
	cleanName, err := library.ValidateName(inv.Args[0])
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "name"})
	}
	sequence := strings.TrimSpace(strings.Join(inv.Args[1:], " "))
	cfg := a.ConfigStore.Load()
	snap := a.readLibrary(a.serial, false)
	existing, hasExisting := findCombo(snap.Combos, cleanName)

	osName := a.defaultOS(cfg)
	if hasExisting {
		osName = library.NormalizeOSDefault(existing.OS)
	}
	if inv.has("os") {
		normalized, err := library.NormalizeOS(inv.str("os"))
		if err != nil {
			return a.fail("validation_error", err.Error(), false, map[string]any{"field": "os"})
		}
		osName = normalized
	}
	if err := library.ValidateForOS(sequence, osName); err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "sequence", "sequence": sequence, "os": osName})
	}

	req := adb.ComboSaveRequest{
		Name:     cleanName,
		Sequence: sequence,
		OS:       osName,
		SetOS:    inv.has("os"),
		Favorite: inv.boolean("fav"),
	}
	if inv.has("fav") {
		req.SetFavorite = true
	}
	if inv.has("emoji") {
		emoji, err := library.ValidateEmoji(inv.str("emoji"))
		if err != nil {
			return a.fail("validation_error", err.Error(), false, map[string]any{"field": "emoji"})
		}
		req.Emoji = emoji
		req.SetEmoji = true
	}
	if inv.has("desc") {
		req.Description = strings.TrimSpace(inv.str("desc"))
		req.SetDescription = true
	}

	previewCombo := map[string]any{"name": cleanName, "sequence": sequence, "os": osName}
	if inv.has("emoji") {
		previewCombo["emoji"] = req.Emoji
	}
	if inv.has("desc") {
		previewCombo["description"] = req.Description
	}
	if inv.has("fav") {
		previewCombo["favorite"] = req.Favorite
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{
			"dry_run": true,
			"saved":   false,
			"target":  "android",
			"updated": hasExisting,
			"combo":   previewCombo,
		}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would save combo %q to Android: %s [%s]\n", cleanName, sequence, osName)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	device := serialOf(gw)
	if err := gw.SaveCombo(req); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	refreshed := a.readLibrary(a.serial, false)
	saved, found := findCombo(refreshed.Combos, cleanName)
	cacheUpdated := refreshed.Source == "android"
	if !found {
		return a.fail("android_rejected", fmt.Sprintf("the Android app did not store combo %q; run 'ghid logs' for details", cleanName), false, map[string]any{
			"device": device,
		})
	}
	out := map[string]any{
		"status":        "saved",
		"target":        "android",
		"updated":       hasExisting,
		"cache_updated": cacheUpdated,
		"device":        device,
		"combo":         saved,
	}
	return a.ok(out, func() {
		verb := "Saved"
		if hasExisting {
			verb = "Updated"
		}
		fmt.Fprintf(a.Stdout, "%s combo %s%q on Android: %s\n", verb, saved.Badge()+" ", saved.Name, saved.Sequence)
	})
}

func runLogin(a *App, inv *invocation) int {
	snap := a.readLibrary(a.serial, false)
	combo, ok := findCombo(snap.Combos, "Login")
	if !ok {
		return a.fail("not_found", "no saved combo named \"Login\"", false, map[string]any{"next": []string{"ghid combos list", "ghid save Login \"<sequence>\""}})
	}
	if inv.boolean("dry-run") {
		osName := library.NormalizeOSDefault(combo.OS)
		steps, valid, errMsg := resolveSteps(combo.Sequence, osName, snap.Payloads)
		if !valid {
			return a.fail("validation_error", errMsg, false, map[string]any{"sequence": combo.Sequence})
		}
		return a.ok(map[string]any{
			"dry_run":      true,
			"dispatched":   false,
			"kind":         "saved",
			"name":         combo.Name,
			"sequence":     combo.Sequence,
			"os":           osName,
			"steps":        steps,
			"payload_refs": payloadRefs(combo.Sequence, snap.Payloads),
			"source":       snap.Source,
		}, func() { printDryRun(a, combo.Name, combo.Sequence, osName, steps) })
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Combo("Login", nil); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{
		"status":     "sent",
		"kind":       "saved",
		"name":       "Login",
		"dispatched": true,
		"device":     serialOf(gw),
		"note":       "Credentials are resolved on the phone from Android Keystore.",
	}, func() {
		fmt.Fprintln(a.Stdout, "Sent saved Login combo. Credentials stay in Android Keystore.")
	})
}

func runLock(a *App, inv *invocation) int {
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "mode": "lock"}, func() {
			fmt.Fprintln(a.Stdout, "DRY RUN · would send lock shortcut")
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Lock(); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": "sent", "mode": "lock", "dispatched": true, "device": serialOf(gw)}, func() {
		fmt.Fprintln(a.Stdout, "Sent lock shortcut.")
	})
}

func runSleep(a *App, inv *invocation) int {
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "mode": "sleep"}, func() {
			fmt.Fprintln(a.Stdout, "DRY RUN · would send sleep sequence")
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.SleepSequence(); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": "sent", "mode": "sleep", "dispatched": true, "device": serialOf(gw)}, func() {
		fmt.Fprintln(a.Stdout, "Sent sleep sequence.")
	})
}

// --- combos resource ---

func runCombosList(a *App, inv *invocation) int {
	osFilter := ""
	if inv.has("os") {
		normalized, err := library.NormalizeOS(inv.str("os"))
		if err != nil {
			return a.fail("validation_error", err.Error(), false, map[string]any{"field": "os"})
		}
		osFilter = normalized
	}
	snap := a.readLibrary(a.serial, inv.boolean("offline"))
	list := make([]library.Combo, 0, len(snap.Combos))
	for _, c := range snap.Combos {
		if osFilter == "" || library.NormalizeOSDefault(c.OS) == osFilter {
			list = append(list, c)
		}
	}
	out := map[string]any{
		"combos":            list,
		"count":             len(list),
		"source":            snap.Source,
		"synced_at":         snap.Meta.SyncedAt,
		"cache_age_seconds": snap.AgeSeconds,
		"os_filter":         osFilter,
	}
	return a.ok(out, func() {
		rows := make([]string, 0, len(list))
		for i, c := range list {
			fav := "  "
			if c.Favorite {
				fav = "★ "
			}
			desc := ""
			if c.Description != "" {
				desc = "  (" + c.Description + ")"
			}
			rows = append(rows, fmt.Sprintf("  %2d. %s%-10s %-24s %s%s", i+1, fav, c.Badge(), c.Name, c.Sequence, desc))
		}
		writeHumanList(a.Stdout, fmt.Sprintf("Saved combos (%s, %d)", snap.Source, len(list)), rows)
	})
}

func runCombosShow(a *App, inv *invocation) int {
	name := strings.TrimSpace(strings.Join(inv.Args, " "))
	snap := a.readLibrary(a.serial, inv.boolean("offline"))
	combo, ok := findCombo(snap.Combos, name)
	if !ok {
		return a.fail("not_found", fmt.Sprintf("no saved combo named %q", name), false, map[string]any{
			"next": []string{"ghid combos list"},
		})
	}
	osName := library.NormalizeOSDefault(combo.OS)
	steps, valid, errMsg := resolveSteps(combo.Sequence, osName, snap.Payloads)
	if !valid {
		return a.fail("validation_error", errMsg, false, map[string]any{"sequence": combo.Sequence})
	}
	out := map[string]any{
		"combo":        combo,
		"os":           osName,
		"steps":        steps,
		"payloads":     hid.ExtractPayloads(combo.Sequence),
		"payload_refs": payloadRefs(combo.Sequence, snap.Payloads),
		"source":       snap.Source,
		"synced_at":    snap.Meta.SyncedAt,
	}
	return a.ok(out, func() {
		fmt.Fprintf(a.Stdout, "\n%s %s\n", combo.Badge(), combo.Name)
		fmt.Fprintf(a.Stdout, "  OS:          %s\n", library.OSLabel(osName))
		fmt.Fprintf(a.Stdout, "  Sequence:    %s\n", combo.Sequence)
		if combo.Description != "" {
			fmt.Fprintf(a.Stdout, "  Description: %s\n", combo.Description)
		}
		fmt.Fprintf(a.Stdout, "  Favorite:    %v\n", combo.Favorite)
		fmt.Fprintln(a.Stdout, "  Steps:")
		for i, step := range steps {
			preview := step.ValuePreview
			if step.Type == "keyboard" {
				preview = fmt.Sprintf("{%s} report=%s", step.Token, step.ReportHex)
			}
			fmt.Fprintf(a.Stdout, "    %2d. %-9s %s\n", i+1, step.Type, preview)
		}
		fmt.Fprintln(a.Stdout)
	})
}

func runCombosFav(a *App, inv *invocation) int {
	name := strings.TrimSpace(strings.Join(inv.Args, " "))
	favorite := !inv.boolean("off")
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "changed": false, "target": "android", "name": name, "favorite": favorite}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would set favorite=%v for %q on Android\n", favorite, name)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.SetFavorite(name, favorite); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	refreshed := a.readLibrary(a.serial, false)
	actual := favorite
	if combo, ok := findCombo(refreshed.Combos, name); ok {
		actual = combo.Favorite
	} else {
		return a.fail("not_found", fmt.Sprintf("no saved combo named %q", name), false, nil)
	}
	return a.ok(map[string]any{
		"status":        "updated",
		"target":        "android",
		"name":          name,
		"favorite":      actual,
		"cache_updated": refreshed.Source == "android",
	}, func() {
		fmt.Fprintf(a.Stdout, "Combo %q favorite=%v\n", name, actual)
	})
}

func confirm(a *App, inv *invocation, prompt string) (bool, int) {
	if inv.boolean("yes") {
		return true, ExitOK
	}
	if !a.jsonMode && a.stdinTTY {
		fmt.Fprintf(a.Stdout, "%s [y/N]: ", prompt)
		var resp string
		_, _ = fmt.Scanln(&resp)
		resp = strings.ToLower(strings.TrimSpace(resp))
		if resp == "y" || resp == "yes" {
			return true, ExitOK
		}
		fmt.Fprintln(a.Stdout, "Aborted.")
		return false, ExitRuntime
	}
	return false, a.fail("confirmation_required", "Pass --yes to confirm this destructive command.", false, nil)
}

func runCombosDelete(a *App, inv *invocation) int {
	name := strings.TrimSpace(strings.Join(inv.Args, " "))
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "deleted": false, "target": "android", "name": name}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would delete combo %q from Android\n", name)
		})
	}
	if ok, code := confirm(a, inv, fmt.Sprintf("Delete combo %q from Android?", name)); !ok {
		return code
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.DeleteCombo(name); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	refreshed := a.readLibrary(a.serial, false)
	_, stillThere := findCombo(refreshed.Combos, name)
	if stillThere {
		return a.fail("android_rejected", fmt.Sprintf("the Android app still has combo %q", name), false, nil)
	}
	return a.ok(map[string]any{
		"status":        "deleted",
		"target":        "android",
		"name":          name,
		"cache_updated": refreshed.Source == "android",
	}, func() {
		fmt.Fprintf(a.Stdout, "Deleted combo %q from Android.\n", name)
	})
}

// --- payloads resource ---

func payloadView(p library.Payload) map[string]any {
	view := map[string]any{
		"name":   p.Name,
		"type":   p.EffectiveType(),
		"secure": p.Secure,
	}
	if p.Secure {
		view["value_location"] = "android_keystore"
	} else {
		view["value_location"] = "android_internal_storage"
		view["value"] = p.Value
	}
	if p.CreatedAt != "" {
		view["created_at"] = p.CreatedAt
	}
	if p.UpdatedAt != "" {
		view["updated_at"] = p.UpdatedAt
	}
	return view
}

func runPayloadsList(a *App, inv *invocation) int {
	snap := a.readLibrary(a.serial, inv.boolean("offline"))
	views := make([]map[string]any, 0, len(snap.Payloads))
	for _, p := range snap.Payloads {
		views = append(views, payloadView(p))
	}
	out := map[string]any{
		"payloads":          views,
		"count":             len(views),
		"source":            snap.Source,
		"synced_at":         snap.Meta.SyncedAt,
		"cache_age_seconds": snap.AgeSeconds,
		"secure_payloads":   "device_only",
	}
	return a.ok(out, func() {
		rows := make([]string, 0, len(views))
		for i, p := range snap.Payloads {
			loc := "local"
			val := p.Value
			if p.Secure {
				loc = "keystore"
				val = "••••••••"
			}
			rows = append(rows, fmt.Sprintf("  %2d. {%-16s} %-4s %-8s %s", i+1, strings.ToUpper(p.Name), p.EffectiveType(), loc, val))
		}
		writeHumanList(a.Stdout, fmt.Sprintf("Payloads (%s, %d)", snap.Source, len(views)), rows)
	})
}

func runPayloadsShow(a *App, inv *invocation) int {
	name := strings.TrimSpace(strings.Join(inv.Args, " "))
	snap := a.readLibrary(a.serial, inv.boolean("offline"))
	p, ok := library.FindPayload(snap.Payloads, name)
	if !ok {
		return a.fail("not_found", fmt.Sprintf("payload %q not found", name), false, map[string]any{
			"next": []string{"ghid payloads list"},
		})
	}
	if p.Secure {
		return a.fail("secure_payload_device_only", fmt.Sprintf("payload {%s} is stored in Android Keystore and is never sent to the CLI; reference {%s} in a run/exec sequence instead", strings.ToUpper(p.Name), strings.ToUpper(p.Name)), false, map[string]any{
			"name":           p.Name,
			"secure":         true,
			"value_location": "android_keystore",
		})
	}
	view := payloadView(p)
	return a.ok(view, func() {
		fmt.Fprintln(a.Stdout, p.Value)
	})
}

func runPayloadsSet(a *App, inv *invocation) int {
	cleanName, err := library.ValidatePayloadName(inv.Args[0])
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "name"})
	}
	pType := strings.ToLower(strings.TrimSpace(inv.str("type")))
	if pType == "" {
		pType = "type"
	}
	if pType != "type" && pType != "raw" {
		return a.fail("validation_error", fmt.Sprintf("unknown payload type %q (use type or raw)", pType), false, map[string]any{"field": "type"})
	}

	var value string
	switch {
	case inv.boolean("clear"):
		value = ""
	case inv.boolean("stdin"):
		data, readErr := io.ReadAll(a.Stdin)
		if readErr != nil {
			return a.fail("validation_error", "failed to read stdin: "+readErr.Error(), false, map[string]any{"field": "stdin"})
		}
		value = strings.TrimRight(string(data), "\r\n")
	case len(inv.Args) > 1:
		value = strings.Join(inv.Args[1:], " ")
	default:
		if env, ok := os.LookupEnv("GHID_PAYLOAD_VALUE"); ok {
			value = env
		} else {
			return a.fail("validation_error", "payload value required: pass value, --stdin, GHID_PAYLOAD_VALUE, or --clear", false, map[string]any{"field": "value"})
		}
	}

	if pType == "raw" && value != "" {
		clean := strings.TrimSpace(value)
		clean = strings.TrimPrefix(clean, "raw:")
		clean = strings.TrimPrefix(clean, "RAW:")
		clean = strings.ReplaceAll(clean, " ", "")
		if _, rawErr := hid.ValidateRaw(clean); rawErr != nil {
			return a.fail("validation_error", rawErr.Error(), false, map[string]any{"field": "value"})
		}
		value = clean
	}

	secure := inv.boolean("secure")
	location := "android_internal_storage"
	if secure {
		location = "android_keystore"
	}
	meta := map[string]any{
		"name":           cleanName,
		"type":           pType,
		"secure":         secure,
		"value_location": location,
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "saved": false, "target": "android", "payload": meta}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would save payload {%s} (%s, %s) on Android\n", strings.ToUpper(cleanName), pType, location)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(value))
	if err := gw.SavePayload(cleanName, encoded, pType, secure); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	refreshed := a.readLibrary(a.serial, false)
	if p, ok := library.FindPayload(refreshed.Payloads, cleanName); ok {
		meta = payloadView(p)
	}
	out := map[string]any{
		"status":        "saved",
		"target":        "android",
		"cache_updated": refreshed.Source == "android",
		"payload":       meta,
	}
	return a.ok(out, func() {
		fmt.Fprintf(a.Stdout, "Saved payload {%s} on Android (%s, %s)\n", strings.ToUpper(cleanName), pType, location)
	})
}

func runPayloadsDelete(a *App, inv *invocation) int {
	name := strings.TrimSpace(strings.Join(inv.Args, " "))
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "deleted": false, "target": "android", "name": name}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would delete payload %q from Android\n", name)
		})
	}
	if ok, code := confirm(a, inv, fmt.Sprintf("Delete payload %q from Android?", name)); !ok {
		return code
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.DeletePayload(name); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	refreshed := a.readLibrary(a.serial, false)
	return a.ok(map[string]any{
		"status":        "deleted",
		"target":        "android",
		"name":          name,
		"cache_updated": refreshed.Source == "android",
	}, func() {
		fmt.Fprintf(a.Stdout, "Deleted payload %q from Android.\n", name)
	})
}

// --- typing, raw, mouse ---

func isPrintableASCII(s string) bool {
	for _, r := range s {
		if r < 0x20 || r > 0x7E {
			return false
		}
	}
	return true
}

func execType(a *App, inv *invocation, text string) int {
	if text == "" {
		return a.fail("validation_error", "text is required", false, map[string]any{"field": "text"})
	}
	if !isPrintableASCII(text) {
		return a.fail("validation_error", "typed text supports printable ASCII only", false, map[string]any{"field": "text"})
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{
			"dry_run":    true,
			"dispatched": false,
			"mode":       "type",
			"text":       text,
			"chars":      len([]rune(text)),
		}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would type %d chars\n", len([]rune(text)))
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Type(text); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{
		"status":     "sent",
		"mode":       "type",
		"chars":      len([]rune(text)),
		"dispatched": true,
		"device":     serialOf(gw),
	}, func() {
		fmt.Fprintf(a.Stdout, "Typed %d chars.\n", len([]rune(text)))
	})
}

func execRaw(a *App, inv *invocation, hexArg string) int {
	clean := strings.ReplaceAll(strings.TrimSpace(hexArg), " ", "")
	rawBytes, err := hid.ValidateRaw(clean)
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "hex"})
	}
	reportID, _ := hid.ReportIDForLength(len(rawBytes))
	var hold time.Duration
	if inv.has("hold") {
		hold, err = parseDelay(inv.str("hold"))
		if err != nil {
			return a.fail("validation_error", fmt.Sprintf("invalid hold duration %q: %v", inv.str("hold"), err), false, map[string]any{"field": "hold"})
		}
	}
	if inv.boolean("dry-run") {
		out := map[string]any{
			"dry_run":    true,
			"dispatched": false,
			"mode":       "raw",
			"raw":        clean,
			"report_id":  reportID,
			"bytes":      len(rawBytes),
		}
		if hold > 0 {
			out["hold_ms"] = hold.Milliseconds()
		}
		return a.ok(out, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would send raw %s (Report ID %d, %d bytes)\n", clean, reportID, len(rawBytes))
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.RawWithHold(clean, hold); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	out := map[string]any{
		"status":     "sent",
		"mode":       "raw",
		"raw":        clean,
		"report_id":  reportID,
		"bytes":      len(rawBytes),
		"dispatched": true,
		"device":     serialOf(gw),
	}
	if hold > 0 {
		out["hold_ms"] = hold.Milliseconds()
	}
	return a.ok(out, func() {
		fmt.Fprintf(a.Stdout, "Sent raw HID report %s (Report ID %d, %d bytes)\n", clean, reportID, len(rawBytes))
	})
}

func parseDelay(raw string) (time.Duration, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if strings.HasSuffix(s, "ms") {
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "ms"), 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(val * float64(time.Millisecond)), nil
	}
	if strings.HasSuffix(s, "s") {
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(val * float64(time.Second)), nil
	}
	return time.ParseDuration(raw)
}

func runQuick(a *App, inv *invocation) int {
	text := strings.Join(inv.Args, " ")
	if inv.boolean("raw") {
		return execRaw(a, inv, text)
	}
	return execType(a, inv, text)
}

func runRaw(a *App, inv *invocation) int {
	return execRaw(a, inv, strings.Join(inv.Args, " "))
}

func runClick(a *App, inv *invocation) int {
	if isCoord, detail := hid.IsCoordinateOrMoveAttempt(inv.Args); isCoord {
		return a.fail("coordinates_not_supported", hid.NoCoordinatesExplanation, false, map[string]any{
			"detail":                    detail,
			"coordinates_supported":     false,
			"cursor_movement_supported": false,
			"usage":                     "ghid click [left|right|middle|double] [--button <b>] [--double] [--count <n>]",
		})
	}
	button := "left"
	if inv.has("button") {
		button = inv.str("button")
	}
	if len(inv.Args) > 1 {
		return a.fail("validation_error", "too many arguments; usage: ghid click [left|right|middle|double]", false, map[string]any{"field": "button"})
	}
	if len(inv.Args) == 1 {
		button = inv.Args[0]
	}
	normButton, isDouble, err := hid.NormalizeClickButton(button)
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "button"})
	}
	count := inv.intVal("count")
	if count == 0 {
		count = 1
	}
	if count < 1 {
		return a.fail("validation_error", "click count must be a positive integer", false, map[string]any{"field": "count"})
	}
	if isDouble || inv.boolean("double") {
		if count == 1 {
			count = 2
		}
	}
	actionName := "click-" + normButton
	if count == 2 && normButton == "left" {
		actionName = "double-click"
	}
	base := map[string]any{
		"command":               "click",
		"button":                normButton,
		"clicks":                count,
		"action":                actionName,
		"report_id":             hid.ReportIDMouse,
		"report_hex":            hid.MouseReportHex(normButton),
		"coordinates_supported": false,
		"cursor_context":        "resting_position",
	}
	if inv.boolean("dry-run") {
		base["dry_run"] = true
		base["dispatched"] = false
		return a.ok(base, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would send %s x%d at resting cursor\n", normButton, count)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Click(normButton, count); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	base["status"] = "sent"
	base["dispatched"] = true
	base["device"] = serialOf(gw)
	base["note"] = "Clicked at the resting cursor position; coordinates and cursor movement are not supported."
	return a.ok(base, func() {
		fmt.Fprintf(a.Stdout, "Clicked %s x%d at resting cursor position.\n", normButton, count)
	})
}

func runMouse(a *App, inv *invocation) int {
	action := strings.TrimSpace(strings.Join(inv.Args, " "))
	parsed, isMouse, err := hid.ParseMouseAction(action)
	if err != nil {
		return a.fail("validation_error", err.Error(), false, map[string]any{"field": "action"})
	}
	if !isMouse {
		return a.fail("validation_error", fmt.Sprintf("unknown mouse action %q (use %s)", action, strings.Join(hid.MouseActions(), ", ")), false, map[string]any{"field": "action"})
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "mode": "mouse", "mouse": parsed.Name}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would send mouse action %s\n", parsed.Name)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Mouse(parsed.Name); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": "sent", "mode": "mouse", "mouse": parsed.Name, "dispatched": true, "device": serialOf(gw)}, func() {
		fmt.Fprintf(a.Stdout, "Sent mouse action %s.\n", parsed.Name)
	})
}

// --- connection and service ---

func runConnect(a *App, inv *invocation) int {
	cfg := a.ConfigStore.Load()
	address := cfg.TargetAddress
	if len(inv.Args) > 0 {
		address = strings.TrimSpace(inv.Args[0])
	}
	if address != "" && !isMAC(address) {
		return a.fail("validation_error", fmt.Sprintf("invalid Bluetooth MAC address %q (expected AA:BB:CC:DD:EE:FF)", address), false, map[string]any{"field": "address"})
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "address": address}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would connect to %s\n", address)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Connect(address); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": "connect_requested", "address": address, "device": serialOf(gw)}, func() {
		fmt.Fprintf(a.Stdout, "Bluetooth connection request sent for %s\n", address)
	})
}

func runDisconnect(a *App, inv *invocation) int {
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "mode": "disconnect"}, func() {
			fmt.Fprintln(a.Stdout, "DRY RUN · would disconnect")
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Disconnect(); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": "disconnected", "device": serialOf(gw)}, func() {
		fmt.Fprintln(a.Stdout, "Disconnected from target.")
	})
}

func runUnpair(a *App, inv *invocation) int {
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "mode": "unpair"}, func() {
			fmt.Fprintln(a.Stdout, "DRY RUN · would unpair target")
		})
	}
	if ok, code := confirm(a, inv, "Remove the Bluetooth pairing bond on the phone?"); !ok {
		return code
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.Unpair(""); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": "unpaired", "device": serialOf(gw)}, func() {
		fmt.Fprintln(a.Stdout, "Unpaired target.")
	})
}

func runService(a *App, inv *invocation) int {
	action := inv.Spec.Name
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "dispatched": false, "service_action": action}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would %s the Android service\n", action)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	var err error
	switch action {
	case "start":
		err = gw.StartService()
	case "stop":
		err = gw.StopService()
	case "restart":
		err = gw.RestartService()
	}
	if err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"status": action + "ed", "service_action": action, "device": serialOf(gw)}, func() {
		fmt.Fprintf(a.Stdout, "Android service %s requested.\n", action)
	})
}

// --- devices ---

func runDevices(a *App, inv *invocation) int {
	action := strings.TrimPrefix(inv.Spec.Name, "devices.")
	cfg := a.ConfigStore.Load()
	switch action {
	case "list":
		devices := cfg.Devices
		if devices == nil {
			devices = []config.TargetDevice{}
		}
		return a.ok(map[string]any{"devices": devices, "count": len(devices)}, func() {
			rows := make([]string, 0, len(devices))
			for _, d := range devices {
				sel := ""
				if d.Selected {
					sel = " [SELECTED]"
				}
				rows = append(rows, fmt.Sprintf("  [%s] %-20s %-20s %s%s", d.Platform, d.Name, d.Address, d.ID, sel))
			}
			writeHumanList(a.Stdout, "Registered target devices", rows)
		})

	case "scan":
		gw, code := a.gateway(a.serial)
		if code != ExitOK {
			return code
		}
		bonded, err := gw.GetBondedDevices()
		if err != nil {
			return a.fail("transport_error", err.Error(), true, nil)
		}
		if bonded == nil {
			bonded = []adb.BondedDevice{}
		}
		return a.ok(map[string]any{"devices": bonded, "count": len(bonded)}, func() {
			rows := make([]string, 0, len(bonded))
			for _, d := range bonded {
				rows = append(rows, fmt.Sprintf("  %-25s %-20s [%s]", d.Name, d.Address, d.Type))
			}
			writeHumanList(a.Stdout, "Bonded Bluetooth devices on phone", rows)
		})

	case "add":
		name := strings.TrimSpace(inv.str("name"))
		addr := strings.TrimSpace(inv.str("addr"))
		platform := strings.ToLower(strings.TrimSpace(inv.str("os")))
		if name == "" {
			return a.fail("validation_error", "device name is required", false, map[string]any{"field": "name"})
		}
		if !isMAC(addr) {
			return a.fail("validation_error", fmt.Sprintf("invalid Bluetooth MAC address %q (expected AA:BB:CC:DD:EE:FF)", addr), false, map[string]any{"field": "addr"})
		}
		if platform != "macos" && platform != "mac" && platform != "windows" && platform != "" {
			return a.fail("validation_error", fmt.Sprintf("unsupported platform %q (use windows or macos)", platform), false, map[string]any{"field": "os"})
		}
		selectNow := inv.boolean("select")
		if inv.boolean("dry-run") {
			return a.ok(map[string]any{
				"dry_run": true,
				"device":  map[string]any{"name": name, "address": strings.ToUpper(addr), "platform": strings.ToLower(platform), "selected": selectNow},
			}, func() {
				fmt.Fprintf(a.Stdout, "DRY RUN · would register %s [%s]\n", name, strings.ToUpper(addr))
			})
		}
		newDev := cfg.AddDevice(name, addr, platform, selectNow)
		if selectNow {
			if gw, err := a.GatewayFactory(a.serial); err == nil {
				_ = gw.Connect(newDev.Address)
			}
		}
		return a.ok(map[string]any{"status": "added", "device": newDev, "devices": cfg.Devices}, func() {
			fmt.Fprintf(a.Stdout, "Registered device %q [%s] (%s).\n", newDev.Name, newDev.Address, newDev.Platform)
		})

	case "select":
		target := strings.TrimSpace(inv.Args[0])
		if inv.boolean("dry-run") {
			return a.ok(map[string]any{"dry_run": true, "target": target}, func() {
				fmt.Fprintf(a.Stdout, "DRY RUN · would select %q\n", target)
			})
		}
		if !cfg.SelectDevice(target) {
			return a.fail("not_found", fmt.Sprintf("device %q not found", target), false, nil)
		}
		dev := cfg.GetSelectedDevice()
		if gw, err := a.GatewayFactory(a.serial); err == nil && dev != nil {
			_ = gw.Connect(dev.Address)
		}
		return a.ok(map[string]any{"status": "selected", "device": dev}, func() {
			if dev != nil {
				fmt.Fprintf(a.Stdout, "Selected target %q [%s].\n", dev.Name, dev.Address)
			}
		})

	case "delete":
		target := strings.TrimSpace(inv.Args[0])
		if inv.boolean("dry-run") {
			return a.ok(map[string]any{"dry_run": true, "deleted": false, "target": target}, func() {
				fmt.Fprintf(a.Stdout, "DRY RUN · would delete device %q\n", target)
			})
		}
		if ok, code := confirm(a, inv, fmt.Sprintf("Unregister device %q?", target)); !ok {
			return code
		}
		deleted, ok := cfg.DeleteDevice(target)
		if !ok || deleted == nil {
			return a.fail("not_found", fmt.Sprintf("device %q not found", target), false, nil)
		}
		return a.ok(map[string]any{"status": "deleted", "device": deleted, "devices": cfg.Devices}, func() {
			fmt.Fprintf(a.Stdout, "Unregistered device %q [%s].\n", deleted.Name, deleted.Address)
		})
	}
	return a.fail("unknown_subcommand", "unknown devices action", false, nil)
}

// --- logs, setup, install, utilities ---

func runLogs(a *App, inv *invocation) int {
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	lines := inv.intVal("lines")
	if lines <= 0 {
		lines = 40
	}
	log, err := gw.GetLogs(lines)
	if err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	split := []string{}
	if strings.TrimSpace(log) != "" {
		split = strings.Split(log, "\n")
	}
	return a.ok(map[string]any{"lines": split, "count": len(split)}, func() {
		if len(split) == 0 {
			fmt.Fprintln(a.Stdout, "No GhostHID log lines found.")
			return
		}
		fmt.Fprintln(a.Stdout, log)
	})
}

func runFileLog(a *App, inv *invocation) int {
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	log, err := gw.GetFileLog()
	if err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	return a.ok(map[string]any{"log": log}, func() { fmt.Fprintln(a.Stdout, log) })
}

func runSetup(a *App, inv *invocation) int {
	cfg := a.ConfigStore.Load()
	targetAddr := cfg.TargetAddress
	if len(inv.Args) > 0 {
		targetAddr = strings.TrimSpace(inv.Args[0])
	}
	if targetAddr != "" && !isMAC(targetAddr) {
		return a.fail("validation_error", fmt.Sprintf("invalid Bluetooth MAC address %q (expected AA:BB:CC:DD:EE:FF)", targetAddr), false, map[string]any{"field": "target"})
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "setup": false, "target": targetAddr}, func() {
			fmt.Fprintf(a.Stdout, "DRY RUN · would set up the phone and connect to %s\n", targetAddr)
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	rep, err := gw.SetupDevice(targetAddr)
	if err != nil {
		return a.fail("setup_failed", err.Error(), true, map[string]any{"report": rep})
	}
	cacheUpdated := a.refreshCache(a.serial)
	out := map[string]any{"setup": true, "report": rep, "cache_updated": cacheUpdated}
	return a.ok(out, func() {
		fmt.Fprintf(a.Stdout, "\nGhostHID Setup\n  Phone:    %s [%s]\n", rep.DeviceModel, rep.DeviceSerial)
		fmt.Fprintf(a.Stdout, "  APK:      installed=%v downloaded=%v\n", rep.ApkInstalled, rep.ApkDownloaded)
		fmt.Fprintf(a.Stdout, "  Service:  started=%v bluetooth=%v registered=%v connected=%v\n", rep.ServiceStarted, rep.BluetoothOn, rep.Registered, rep.Connected)
		fmt.Fprintf(a.Stdout, "  Cache:    refreshed=%v\n", cacheUpdated)
	})
}

func runInstallApk(a *App, inv *invocation) int {
	path := ""
	if len(inv.Args) > 0 {
		path = strings.TrimSpace(inv.Args[0])
	}
	if inv.boolean("dry-run") {
		return a.ok(map[string]any{"dry_run": true, "installed": false, "path": path, "package": adb.PackageName}, func() {
			fmt.Fprintln(a.Stdout, "DRY RUN · would install GhostHID APK")
		})
	}
	gw, code := a.gateway(a.serial)
	if code != ExitOK {
		return code
	}
	if err := gw.InstallApk(path); err != nil {
		return a.fail("transport_error", err.Error(), true, nil)
	}
	_ = gw.StartService()
	return a.ok(map[string]any{"installed": true, "package": adb.PackageName, "path": path, "service_started": true}, func() {
		fmt.Fprintln(a.Stdout, "Installed GhostHID APK and started the service.")
	})
}

func runInstallBin(a *App, inv *invocation) int {
	exePath, err := os.Executable()
	if err != nil {
		return a.fail("runtime_error", "cannot resolve current binary path: "+err.Error(), false, nil)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return a.fail("runtime_error", "cannot resolve home dir: "+err.Error(), false, nil)
	}
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		return a.fail("runtime_error", "create bin dir: "+err.Error(), false, nil)
	}
	symlinkPath := filepath.Join(binDir, "ghid")
	_ = os.Remove(symlinkPath)
	if err := os.Symlink(exePath, symlinkPath); err != nil {
		return a.fail("runtime_error", "create symlink: "+err.Error(), false, nil)
	}
	manDir := filepath.Join(home, ".local", "share", "man", "man1")
	_ = os.MkdirAll(manDir, 0755)
	cwd, _ := os.Getwd()
	manSrc := filepath.Join(cwd, "man", "ghid.1")
	manDest := filepath.Join(manDir, "ghid.1")
	manInstalled := false
	if _, err := os.Stat(manSrc); err == nil {
		_ = os.Remove(manDest)
		if os.Symlink(manSrc, manDest) == nil {
			manInstalled = true
		}
	}
	return a.ok(map[string]any{"symlink": symlinkPath, "target": exePath, "man_installed": manInstalled}, func() {
		fmt.Fprintf(a.Stdout, "Linked %s -> %s\n", symlinkPath, exePath)
		if manInstalled {
			fmt.Fprintf(a.Stdout, "Installed man page %s -> %s\n", manDest, manSrc)
		}
	})
}

func runUninstallBin(a *App, inv *invocation) int {
	home, _ := os.UserHomeDir()
	symlinkPath := filepath.Join(home, ".local", "bin", "ghid")
	manDest := filepath.Join(home, ".local", "share", "man", "man1", "ghid.1")
	_ = os.Remove(symlinkPath)
	_ = os.Remove(manDest)
	return a.ok(map[string]any{"removed_symlink": symlinkPath, "removed_man": manDest}, func() {
		fmt.Fprintln(a.Stdout, "Uninstalled ghid symlink and man page.")
	})
}

func runMan(a *App, inv *invocation) int {
	cmd := exec.Command("man", "ghid")
	cmd.Stdout = a.Stdout
	cmd.Stderr = a.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		return a.fail("runtime_error", "failed to open man page: "+err.Error(), false, nil)
	}
	return a.ok(map[string]any{"opened": true}, nil)
}
