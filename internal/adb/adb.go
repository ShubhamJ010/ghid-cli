package adb

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ShubhamJ010/ghid-cli/internal/hid"
)

const (
	PackageName           = "com.sj010.ghid"
	ServiceName           = "com.sj010.ghid/.service.HidService"
	ReceiverName          = "com.sj010.ghid/.service.HidCommandReceiver"
	ActionCmd             = "com.sj010.ghid.ACTION_CMD"
	ActionLock            = "com.sj010.ghid.ACTION_LOCK"
	StatusFileRemote      = "/sdcard/Android/data/com.sj010.ghid/files/status.json"
	LogFileRemote         = "/sdcard/Android/data/com.sj010.ghid/files/gateway.log"
	AppMainActivity       = "com.sj010.ghid/.MainActivity"
	AppCombosFileRemote   = "/sdcard/Android/data/com.sj010.ghid/files/combos.json"
	AppPayloadsFileRemote = "/sdcard/Android/data/com.sj010.ghid/files/payloads.json"
)

type Device struct {
	Serial string `json:"serial"`
	State  string `json:"state"`
	Model  string `json:"model,omitempty"`
}

// GatewayStatus mirrors status.json on the Android host. OS fields come from
// the passive fingerprinting engine (ADR-007) and stay empty on older builds.
type GatewayStatus struct {
	Registered      bool   `json:"registered"`
	Connected       bool   `json:"connected"`
	State           string `json:"state"`
	Target          string `json:"target"`
	Address         string `json:"address"`
	OS              string `json:"os"`
	OSConfidence    string `json:"os_confidence,omitempty"`
	DetectionMethod string `json:"detection_method,omitempty"`
	Updated         string `json:"updated"`
}

type Manager struct {
	AdbPath string
	Serial  string
	Root    string
	runner  Runner
}

func NewManager(serial string) (*Manager, error) {
	runner, err := NewExecRunner()
	if err != nil {
		return nil, err
	}

	root, _ := os.Getwd()
	return &Manager{
		AdbPath: runner.AdbPath(),
		Serial:  serial,
		Root:    root,
		runner:  runner,
	}, nil
}

// IsAvailable reports whether this manager is initialized with an active device serial.
func (m *Manager) IsAvailable() bool {
	return m != nil && m.Serial != ""
}

func (m *Manager) Run(args ...string) (string, error) {
	if m.runner == nil {
		r, err := NewExecRunner()
		if err != nil {
			return "", err
		}
		m.runner = r
		m.AdbPath = r.AdbPath()
	}
	return m.runner.Run(m.Serial, args...)
}

func (m *Manager) GetDevices() ([]Device, error) {
	if m.runner == nil {
		r, err := NewExecRunner()
		if err != nil {
			return nil, err
		}
		m.runner = r
		m.AdbPath = r.AdbPath()
	}

	out, err := m.runner.Run("", "devices", "-l")
	if err != nil {
		return nil, err
	}

	var devices []Device
	lines := strings.Split(out, "\n")
	if len(lines) <= 1 {
		return devices, nil
	}

	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		dev := Device{
			Serial: fields[0],
			State:  fields[1],
		}
		for _, f := range fields[2:] {
			if strings.HasPrefix(f, "model:") {
				dev.Model = strings.TrimPrefix(f, "model:")
			}
		}
		devices = append(devices, dev)
	}
	return devices, nil
}

func (m *Manager) SelectDevice() (*Device, error) {
	devices, err := m.GetDevices()
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return nil, errors.New("no Android device detected via USB or Wireless ADB")
	}

	if m.Serial != "" {
		for _, d := range devices {
			if d.Serial == m.Serial {
				if d.State == "unauthorized" {
					return &d, errors.New("device is unauthorized. Please accept the USB debugging prompt on your phone screen")
				}
				if d.State == "offline" {
					return &d, errors.New("device is offline")
				}
				return &d, nil
			}
		}
		return nil, fmt.Errorf("device serial '%s' not found", m.Serial)
	}

	for _, d := range devices {
		if d.State == "device" {
			m.Serial = d.Serial
			return &d, nil
		}
	}

	first := devices[0]
	if first.State == "unauthorized" {
		return &first, errors.New("device is unauthorized. Please unlock phone and accept 'Allow USB debugging'")
	}
	return &first, fmt.Errorf("device in state '%s'", first.State)
}

func (m *Manager) IsPackageInstalled() bool {
	out, err := m.Run("shell", "pm", "list", "packages", PackageName)
	if err != nil {
		return false
	}
	return strings.Contains(out, "package:"+PackageName)
}

func (m *Manager) InstallApk(customPath string) error {
	if customPath == "" {
		return m.InstallReleaseApk(DefaultGhostHidRepo)
	}
	_, err := m.Run("install", "-g", "-r", customPath)
	if err != nil {
		if strings.Contains(err.Error(), "unknown option -g") || strings.Contains(err.Error(), "invalid option") {
			_, err = m.Run("install", "-r", customPath)
		}
		if err != nil {
			return err
		}
	}
	m.GrantAllPermissions()
	_, _ = m.Run("shell", "am", "force-stop", PackageName)
	return nil
}

func (m *Manager) GetBluetoothState() bool {
	out, err := m.Run("shell", "settings", "get", "global", "bluetooth_on")
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == "1"
}

func (m *Manager) GetDeviceModel() string {
	out, err := m.Run("shell", "getprop", "ro.product.model")
	if err != nil || strings.TrimSpace(out) == "" {
		return "Android Device"
	}
	return strings.TrimSpace(out)
}

// GetDeviceName retrieves the dynamic, user-facing Bluetooth or device name of the connected phone.
func (m *Manager) GetDeviceName() string {
	cmd := `for k in "secure bluetooth_name" "global bluetooth_name" "global device_name" "system bluetooth_name"; do v=$(settings get $k 2>/dev/null); if [ -n "$v" ] && [ "$v" != "null" ]; then echo "$v"; exit 0; fi; done; m=$(getprop ro.product.marketname); if [ -n "$m" ]; then echo "$m"; exit 0; fi; getprop ro.product.model`
	out, err := m.Run("shell", cmd)
	if err == nil {
		name := strings.TrimSpace(out)
		if name != "" && name != "null" {
			return name
		}
	}

	model := m.GetDeviceModel()
	if model != "" && model != "Android Device" {
		return model
	}

	return "Android Device"
}

type BondedDevice struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Type    string `json:"type"`
}

var (
	macRegex  = regexp.MustCompile(`(?i)\b([0-9A-Fa-f]{2}[:-]){5}([0-9A-Fa-f]{2})\b`)
	typeRegex = regexp.MustCompile(`\[\s*([^\]]+)\s*\]`)
)

// GetBondedBluetoothDevices parses bonded/paired devices from dumpsys bluetooth_manager.
func (m *Manager) GetBondedBluetoothDevices() ([]BondedDevice, error) {
	out, err := m.Run("shell", "dumpsys", "bluetooth_manager")
	if err != nil {
		return nil, err
	}
	return parseBondedDevices(out), nil
}

func parseBondedDevices(out string) []BondedDevice {
	var devices []BondedDevice
	lines := strings.Split(out, "\n")
	inBonded := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Bonded devices:") {
			inBonded = true
			continue
		}
		if inBonded {
			if trimmed == "" || strings.HasPrefix(trimmed, "AdapterState:") || strings.HasPrefix(trimmed, "mSnoopLogSetting") || strings.HasPrefix(trimmed, "Bond Events:") {
				break
			}
			macMatch := macRegex.FindString(trimmed)
			if macMatch == "" {
				continue
			}
			devType := "BR/EDR"
			if tMatch := typeRegex.FindStringSubmatch(trimmed); len(tMatch) > 1 {
				devType = strings.TrimSpace(tMatch[1])
			}
			name := ""
			if idx := strings.Index(trimmed, "]"); idx != -1 && idx+1 < len(trimmed) {
				name = strings.TrimSpace(trimmed[idx+1:])
			} else {
				name = strings.TrimSpace(strings.Replace(trimmed, macMatch, "", 1))
			}
			if name == "" {
				name = "Bluetooth Device"
			}
			devices = append(devices, BondedDevice{
				Address: strings.ToUpper(macMatch),
				Name:    name,
				Type:    devType,
			})
		}
	}
	return devices
}

// broadcastArgs is the common head of every gateway broadcast.
//
// --receiver-foreground marks the intent as a foreground broadcast. GhostHID is
// a UI-less foreground service, and OEM ROMs (and Android's own background
// broadcast deferral) otherwise park commands in a "deliver until active" queue
// that never clears, because a service-only app never becomes active. The flag
// makes delivery immediate.
func broadcastArgs(action string) []string {
	return []string{"shell", "am", "broadcast", "--receiver-foreground", "-n", ReceiverName, "-a", action}
}

func (m *Manager) StartGateway() error {
	_, _ = m.Run("shell", "dumpsys", "deviceidle", "whitelist", "+"+PackageName)
	_, err := m.Run("shell", "am", "start-foreground-service", "-n", ServiceName)
	return err
}

func (m *Manager) StopGateway() error {
	_, _ = m.Run("shell", "dumpsys", "deviceidle", "whitelist", "+"+PackageName)
	_, _ = m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "stop")...)
	_, err := m.Run("shell", "am", "stopservice", "-n", ServiceName)
	return err
}

func (m *Manager) GetStatus() GatewayStatus {
	fallback := GatewayStatus{
		Registered: false,
		Connected:  false,
		State:      "OFFLINE",
		Target:     "none",
		Address:    "none",
		OS:         "unknown",
		Updated:    "none",
	}

	out, err := m.Run("shell", "cat", StatusFileRemote)
	if err != nil || !strings.HasPrefix(strings.TrimSpace(out), "{") {
		return fallback
	}

	out = strings.TrimSpace(out)
	if strings.HasPrefix(out, "{") && strings.HasSuffix(out, "}") {
		var status GatewayStatus
		if err := json.Unmarshal([]byte(out), &status); err == nil {
			if strings.TrimSpace(status.OS) == "" {
				status.OS = "unknown"
			}
			return status
		}
	}
	return fallback
}

func (m *Manager) ConnectTarget(address string) error {
	args := append(broadcastArgs(ActionCmd), "--es", "cmd", "connect")
	if address != "" {
		args = append(args, "--es", "address", address)
	}
	_, err := m.Run(args...)
	return err
}

func (m *Manager) DisconnectTarget() error {
	_, err := m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "disconnect")...)
	return err
}

func (m *Manager) UnpairTarget() error {
	_, err := m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "unpair")...)
	return err
}

func (m *Manager) SendLock() error {
	_, err := m.Run(broadcastArgs(ActionLock)...)
	return err
}

// shellQuote makes one argument survive `adb shell`'s space-joined command
// line, so sequences with spaces, quotes, or shell metacharacters arrive intact.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

// SendCombo sends a saved combo name or an ad-hoc sequence as one broadcast.
// The phone resolves saved names and payloads (including secure values) and
// executes the batch as one FIFO job. Overrides are ephemeral and never saved.
func (m *Manager) SendCombo(keys string, payloads map[string]string) error {
	args := append(broadcastArgs(ActionCmd),
		"--es", "cmd", "combo",
		"--es", "keys", shellQuote(keys),
	)
	if len(payloads) > 0 {
		data, err := json.Marshal(payloads)
		if err != nil {
			return err
		}
		// Base64 keeps JSON quotes, braces, and raw: markers intact through the
		// remote shell without relying on platform-specific escaping.
		args = append(args, "--es", "payloads_b64", base64.StdEncoding.EncodeToString(data))
	}
	_, err := m.Run(args...)
	return err
}

// ComboSaveRequest describes a phone-side library upsert.
// Set flags gate optional extras so the phone preserves existing values.
type ComboSaveRequest struct {
	Name           string
	Sequence       string
	OS             string
	SetOS          bool
	Emoji          string
	SetEmoji       bool
	Description    string
	SetDescription bool
	Favorite       bool
	SetFavorite    bool
}

// SendComboSave writes a named combo into the Android app library.
func (m *Manager) SendComboSave(req ComboSaveRequest) error {
	args := append(broadcastArgs(ActionCmd),
		"--es", "cmd", "combo_save",
		"--es", "name", shellQuote(req.Name),
		"--es", "sequence", shellQuote(req.Sequence),
	)
	if req.SetOS && req.OS != "" {
		args = append(args, "--es", "os", req.OS)
	}
	if req.SetEmoji {
		args = append(args, "--es", "emoji", shellQuote(req.Emoji))
	}
	if req.SetDescription {
		args = append(args, "--es", "description", shellQuote(req.Description))
	}
	if req.SetFavorite {
		args = append(args, "--ez", "favorite", strconv.FormatBool(req.Favorite))
	}
	_, err := m.Run(args...)
	return err
}

// SendComboFavorite sets a combo favorite flag in the Android app library.
func (m *Manager) SendComboFavorite(name string, favorite bool) error {
	args := append(broadcastArgs(ActionCmd),
		"--es", "cmd", "combo_fav",
		"--es", "name", shellQuote(name),
		"--ez", "favorite", strconv.FormatBool(favorite),
	)
	_, err := m.Run(args...)
	return err
}

// SendComboDelete removes a combo from the Android app library.
func (m *Manager) SendComboDelete(name string) error {
	return m.sendNamedLibraryOp("combo_delete", name)
}

// SendPayloadDelete removes a payload from the Android app library.
func (m *Manager) SendPayloadDelete(name string) error {
	return m.sendNamedLibraryOp("payload_delete", name)
}

func (m *Manager) sendNamedLibraryOp(cmd, name string) error {
	args := append(broadcastArgs(ActionCmd),
		"--es", "cmd", cmd,
		"--es", "name", shellQuote(name),
	)
	_, err := m.Run(args...)
	return err
}

// SendPayloadSave writes a payload into the Android app library. The value is
// base64-encoded so secret text never needs shell escaping on the wire.
func (m *Manager) SendPayloadSave(name, valueB64, payloadType string, secure bool) error {
	args := append(broadcastArgs(ActionCmd),
		"--es", "cmd", "payload_save",
		"--es", "name", shellQuote(name),
		"--es", "type", payloadType,
		"--es", "value_b64", valueB64,
	)
	if secure {
		args = append(args, "--ez", "secure", "true")
	}
	_, err := m.Run(args...)
	return err
}

// ReadLibraryMirror reads the scrubbed library snapshot the Android app keeps
// for the CLI cache. It never contains secure payload values.
func (m *Manager) ReadLibraryMirror() ([]byte, []byte, error) {
	// Ask the app to flush its app-private library into the scrubbed mirror
	// first; the receiver handles this synchronously before returning.
	_, _ = m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "state_export")...)
	combosRaw, err := m.Run("shell", "cat", AppCombosFileRemote)
	if err != nil || !strings.HasPrefix(strings.TrimSpace(combosRaw), "[") {
		return nil, nil, errors.New("android library mirror missing; update and start the GhostHID app (ghid setup)")
	}
	payloadsRaw, err := m.Run("shell", "cat", AppPayloadsFileRemote)
	if err != nil || !strings.HasPrefix(strings.TrimSpace(payloadsRaw), "[") {
		return nil, nil, errors.New("android payloads mirror missing; update and start the GhostHID app (ghid setup)")
	}
	return []byte(strings.TrimSpace(combosRaw)), []byte(strings.TrimSpace(payloadsRaw)), nil
}

// SendClick dispatches a mouse click at the resting cursor position.
// button is "left", "right", or "middle". count is the number of clicks (1 for single, 2 for double).
func (m *Manager) SendClick(button string, count int) error {
	normButton, isDouble, err := hid.NormalizeClickButton(button)
	if err != nil {
		return err
	}
	if isDouble && count == 1 {
		count = 2
	}
	if count < 1 {
		count = 1
	}

	// For maximum compatibility across all existing and new APK builds:
	// If count == 1, map directly to canonical mouse action (click-left, click-right, click-middle).
	// If count == 2 and button is left, map to double-click.
	if count == 1 {
		return m.SendMouse("click-" + normButton)
	}
	if count == 2 && normButton == "left" {
		return m.SendMouse(hid.MouseDoubleClick)
	}

	// For count > 2 or right/middle double-clicks, dispatch sequence of clicks with proper gap.
	for i := 0; i < count; i++ {
		if i > 0 {
			time.Sleep(90 * time.Millisecond)
		}
		if err := m.SendMouse("click-" + normButton); err != nil {
			return err
		}
	}
	return nil
}

// SendMouse dispatches a single mouse gesture through the phone.
func (m *Manager) SendMouse(action string) error {
	parsed, ok, err := hid.ParseMouseAction(action)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("unknown mouse action %q (use %s)", action, strings.Join(hid.MouseActions(), ", "))
	}
	return m.sendMouseAction(parsed)
}

func (m *Manager) sendMouseAction(action hid.MouseAction) error {
	_, err := m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "mouse", "--es", "action", action.Name)...)
	return err
}

func (m *Manager) TypeText(text string) error {
	_, err := m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "type", "--es", "text", shellQuote(text))...)
	return err
}

func (m *Manager) SendRawWithHold(hexReport string, hold time.Duration) error {
	cleanHex := strings.ReplaceAll(hexReport, " ", "")
	if _, err := hid.ValidateRaw(cleanHex); err != nil {
		return err
	}
	args := append(broadcastArgs(ActionCmd), "--es", "cmd", "raw", "--es", "hex", cleanHex)
	if hold > 0 {
		args = append(args, "--el", "hold_ms", strconv.FormatInt(hold.Milliseconds(), 10))
	}
	_, err := m.Run(args...)
	return err
}

func (m *Manager) SendSleepSequence() error {
	_, err := m.Run(append(broadcastArgs(ActionCmd), "--es", "cmd", "sleep")...)
	return err
}

func (m *Manager) GetLogs(lines int) (string, error) {
	out, err := m.Run("logcat", "-d")
	if err != nil {
		return "", err
	}
	allLines := strings.Split(out, "\n")
	var matched []string
	for _, l := range allLines {
		if strings.Contains(strings.ToUpper(l), "GHOST_HID") {
			matched = append(matched, l)
		}
	}
	if len(matched) > lines {
		matched = matched[len(matched)-lines:]
	}
	return strings.Join(matched, "\n"), nil
}

func (m *Manager) GetFileLog() (string, error) {
	out, err := m.Run("shell", "cat", LogFileRemote)
	if err != nil || strings.TrimSpace(out) == "" {
		return "Remote gateway.log empty or missing.", nil
	}
	return strings.TrimSpace(out), nil
}
