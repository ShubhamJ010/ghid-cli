package gateway

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ShubhamJ010/ghid-cli/internal/adb"
	"github.com/ShubhamJ010/ghid-cli/internal/config"
	"github.com/ShubhamJ010/ghid-cli/internal/hid"
)

// DoctorCheck represents an individual component health check.
type DoctorCheck struct {
	Name   string `json:"name"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

// DoctorReport contains the full system diagnostic status.
type DoctorReport struct {
	Version           string               `json:"version"`
	AdbPath           string               `json:"adb_path"`
	AdbAvailable      bool                 `json:"adb_available"`
	DeviceConnected   bool                 `json:"device_connected"`
	DeviceModel       string               `json:"device_model"`
	DeviceName        string               `json:"device_name,omitempty"`
	DeviceSerial      string               `json:"device_serial"`
	ApkInstalled      bool                 `json:"apk_installed"`
	BluetoothOn       bool                 `json:"bluetooth_on"`
	GatewayRegistered bool                 `json:"gateway_registered"`
	GatewayConnected  bool                 `json:"gateway_connected"`
	TargetLaptop      string               `json:"target_laptop"`
	TargetAddress     string               `json:"target_address"`
	SelectedDevice    *config.TargetDevice `json:"selected_device,omitempty"`
	RegisteredDevices int                  `json:"registered_devices"`
	Checks            []DoctorCheck        `json:"checks,omitempty"`
}

// Controller defines the deep module interface for GhostHID gateway operations.
type Controller interface {
	Status() (adb.GatewayStatus, error)
	Doctor(version string, cfg config.Config) (DoctorReport, error)
	EnsureDevice() (*adb.Device, error)
	Connect(targetAddr string) error
	Disconnect() error
	Unpair(targetAddr string) error
	StartService() error
	StopService() error
	RestartService() error
	Lock() error
	SleepSequence() error
	Type(text string) error
	Combo(keys string, payloads map[string]string) error
	Click(button string, count int) error
	Mouse(action string) error
	RawWithHold(hexReport string, hold time.Duration) error
	SaveCombo(req adb.ComboSaveRequest) error
	SetFavorite(name string, favorite bool) error
	DeleteCombo(name string) error
	SavePayload(name, valueB64, payloadType string, secure bool) error
	DeletePayload(name string) error
	LibraryMirror() ([]byte, []byte, error)
	GetLogs(lines int) (string, error)
	GetFileLog() (string, error)
	InstallApk(path string) error
	SetupDevice(targetAddr string) (*adb.SetupReport, error)
	GetBondedDevices() ([]adb.BondedDevice, error)
	Manager() *adb.Manager
}

// Gateway implements Controller using an underlying adb.Manager.
type Gateway struct {
	mgr *adb.Manager
}

func New(mgr *adb.Manager) *Gateway {
	return &Gateway{mgr: mgr}
}

func (g *Gateway) Manager() *adb.Manager {
	return g.mgr
}

func (g *Gateway) Status() (adb.GatewayStatus, error) {
	if g.mgr == nil {
		return adb.GatewayStatus{}, errors.New("adb manager not initialized")
	}
	return g.mgr.GetStatus(), nil
}

func (g *Gateway) EnsureDevice() (*adb.Device, error) {
	if g.mgr == nil {
		return nil, errors.New("adb manager not initialized")
	}
	return g.mgr.SelectDevice()
}

func (g *Gateway) Connect(targetAddr string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.ConnectTarget(targetAddr)
}

func (g *Gateway) Disconnect() error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.DisconnectTarget()
}

func (g *Gateway) Unpair(targetAddr string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.UnpairTarget()
}

func (g *Gateway) StartService() error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.StartGateway()
}

func (g *Gateway) StopService() error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.StopGateway()
}

func (g *Gateway) RestartService() error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	_ = g.mgr.StopGateway()
	time.Sleep(500 * time.Millisecond)
	return g.mgr.StartGateway()
}

func (g *Gateway) Lock() error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendLock()
}

func (g *Gateway) SleepSequence() error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendSleepSequence()
}

func (g *Gateway) Type(text string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.TypeText(text)
}

func (g *Gateway) Combo(keys string, payloads map[string]string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	if _, err := hid.ParseSequence(keys); err != nil {
		// A saved combo name is not a DSL sequence; let the phone resolve it.
		if strings.ContainsAny(keys, "{}") {
			return fmt.Errorf("invalid combo sequence: %w", err)
		}
	}
	return g.mgr.SendCombo(keys, payloads)
}

func (g *Gateway) Click(button string, count int) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendClick(button, count)
}

func (g *Gateway) Mouse(action string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendMouse(action)
}

func (g *Gateway) RawWithHold(hexReport string, hold time.Duration) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	if _, err := hid.ValidateRaw(hexReport); err != nil {
		return err
	}
	return g.mgr.SendRawWithHold(hexReport, hold)
}

func (g *Gateway) SaveCombo(req adb.ComboSaveRequest) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendComboSave(req)
}

func (g *Gateway) SetFavorite(name string, favorite bool) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendComboFavorite(name, favorite)
}

func (g *Gateway) DeleteCombo(name string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendComboDelete(name)
}

func (g *Gateway) SavePayload(name, valueB64, payloadType string, secure bool) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendPayloadSave(name, valueB64, payloadType, secure)
}

func (g *Gateway) DeletePayload(name string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.SendPayloadDelete(name)
}

func (g *Gateway) LibraryMirror() ([]byte, []byte, error) {
	if g.mgr == nil {
		return nil, nil, errors.New("adb manager not initialized")
	}
	return g.mgr.ReadLibraryMirror()
}

func (g *Gateway) GetLogs(lines int) (string, error) {
	if g.mgr == nil {
		return "", errors.New("adb manager not initialized")
	}
	return g.mgr.GetLogs(lines)
}

func (g *Gateway) GetFileLog() (string, error) {
	if g.mgr == nil {
		return "", errors.New("adb manager not initialized")
	}
	return g.mgr.GetFileLog()
}

func (g *Gateway) InstallApk(path string) error {
	if g.mgr == nil {
		return errors.New("adb manager not initialized")
	}
	return g.mgr.InstallApk(path)
}

func (g *Gateway) SetupDevice(targetAddr string) (*adb.SetupReport, error) {
	if g.mgr == nil {
		return nil, errors.New("adb manager not initialized")
	}
	return g.mgr.SetupDevice(targetAddr)
}

func (g *Gateway) GetBondedDevices() ([]adb.BondedDevice, error) {
	if g.mgr == nil {
		return nil, errors.New("adb manager not initialized")
	}
	if _, err := g.EnsureDevice(); err != nil {
		return nil, err
	}
	return g.mgr.GetBondedBluetoothDevices()
}

func (g *Gateway) Doctor(version string, cfg config.Config) (DoctorReport, error) {
	if g.mgr == nil {
		return DoctorReport{}, errors.New("adb manager not initialized")
	}

	dev, devErr := g.mgr.SelectDevice()
	pkgInstalled := g.mgr.IsPackageInstalled()
	btOn := g.mgr.GetBluetoothState()
	status := g.mgr.GetStatus()
	selDev := cfg.GetSelectedDevice()

	targetDesc := "None"
	if selDev != nil {
		targetDesc = fmt.Sprintf("%s [%s] (%s)", selDev.Name, selDev.Address, selDev.Platform)
	}

	phoneName := g.mgr.GetDeviceName()
	if cfg.PhoneName != "" {
		phoneName = cfg.PhoneName
	}

	checks := []DoctorCheck{
		{Name: "ADB Executable", Pass: true, Detail: g.mgr.AdbPath},
		{Name: "Android Device", Pass: devErr == nil, Detail: fmt.Sprintf("%s [%s]", phoneName, g.mgr.Serial)},
		{Name: "GhostHID APK", Pass: pkgInstalled, Detail: adb.PackageName},
		{Name: "Phone Bluetooth State", Pass: btOn, Detail: "Enabled"},
		{Name: "Bluetooth HID Profile (SDP)", Pass: status.Registered, Detail: "Registered"},
		{Name: "Target Laptop Connection", Pass: status.Connected, Detail: fmt.Sprintf("%s [%s]", status.Target, status.Address)},
		{Name: "Configured Active Target", Pass: selDev != nil, Detail: targetDesc},
	}

	return DoctorReport{
		Version:           version,
		AdbPath:           g.mgr.AdbPath,
		AdbAvailable:      true,
		DeviceConnected:   dev != nil && devErr == nil,
		DeviceModel:       g.mgr.GetDeviceModel(),
		DeviceName:        phoneName,
		DeviceSerial:      g.mgr.Serial,
		ApkInstalled:      pkgInstalled,
		BluetoothOn:       btOn,
		GatewayRegistered: status.Registered,
		GatewayConnected:  status.Connected,
		TargetLaptop:      status.Target,
		TargetAddress:     status.Address,
		SelectedDevice:    selDev,
		RegisteredDevices: len(cfg.Devices),
		Checks:            checks,
	}, nil
}
