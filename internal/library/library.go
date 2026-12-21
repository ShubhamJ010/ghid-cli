// Package library holds the read models and validation rules for combos and
// payloads. The Android app owns the real data; the CLI only caches and reads it.
package library

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/ShubhamJ010/ghid-cli/internal/hid"
)

const (
	OSWindows = "windows"
	OSMacOS   = "macos"
	OSLinux   = "linux"
)

// Combo mirrors the Android Combo JSON.
type Combo struct {
	Name        string             `json:"name"`
	Sequence    string             `json:"sequence"`
	Payloads    map[string]Payload `json:"payloads,omitempty"`
	OS          string             `json:"os"`
	Emoji       string             `json:"emoji,omitempty"`
	Description string             `json:"description,omitempty"`
	Favorite    bool               `json:"favorite,omitempty"`
	CreatedAt   string             `json:"created_at,omitempty"`
}

// Payload mirrors the scrubbed Android Payload JSON in the CLI cache.
type Payload struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Value     string `json:"value,omitempty"`
	Secure    bool   `json:"secure"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func (p Payload) EffectiveType() string {
	if strings.EqualFold(p.Type, "raw") {
		return "raw"
	}
	return "type"
}

func OSTokens() []string {
	return []string{OSWindows, OSMacOS, OSLinux}
}

func OSLabel(osName string) string {
	switch NormalizeOSDefault(osName) {
	case OSMacOS:
		return "macOS"
	case OSLinux:
		return "Linux"
	default:
		return "Windows"
	}
}

func OSShortTag(osName string) string {
	switch NormalizeOSDefault(osName) {
	case OSMacOS:
		return "mac"
	case OSLinux:
		return "linux"
	default:
		return "win"
	}
}

// NormalizeOS canonicalizes accepted OS aliases and rejects unknown tags.
func NormalizeOS(osName string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "", OSWindows, "win", "windows-11", "windows11":
		return OSWindows, nil
	case OSMacOS, "mac", "osx", "darwin", "apple":
		return OSMacOS, nil
	case OSLinux, "gnu/linux", "ubuntu", "arch", "fedora":
		return OSLinux, nil
	default:
		return "", fmt.Errorf("unknown os %q (use %s)", osName, strings.Join(OSTokens(), ", "))
	}
}

func NormalizeOSDefault(osName string) string {
	normalized, err := NormalizeOS(osName)
	if err != nil {
		return OSWindows
	}
	return normalized
}

func (c Combo) Badge() string {
	if emoji := strings.TrimSpace(c.Emoji); emoji != "" {
		return emoji
	}
	return "[" + OSShortTag(c.OS) + "]"
}

// ValidateName trims and checks a combo name.
func ValidateName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return "", errors.New("combo name is required")
	}
	if len([]rune(clean)) > 40 {
		return "", errors.New("combo name must be 40 characters or fewer")
	}
	return clean, nil
}

// ValidateEmoji trims an optional combo icon and rejects plain ASCII text.
func ValidateEmoji(emoji string) (string, error) {
	clean := strings.TrimSpace(emoji)
	if clean == "" {
		return "", nil
	}
	if len([]rune(clean)) > 12 {
		return "", errors.New("combo emoji must be 12 characters or fewer")
	}
	for _, r := range clean {
		if unicode.IsSpace(r) {
			return "", errors.New("combo emoji cannot contain spaces")
		}
		if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return "", errors.New("combo emoji must be an emoji, not text")
		}
	}
	return clean, nil
}

// ValidatePayloadName checks a payload identifier.
func ValidatePayloadName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	clean = strings.TrimPrefix(clean, "{")
	clean = strings.TrimSuffix(clean, "}")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return "", errors.New("payload name is required")
	}
	if len([]rune(clean)) > 40 {
		return "", errors.New("payload name must be 40 characters or fewer")
	}
	for _, r := range clean {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return "", errors.New("payload name can only contain letters, numbers, underscores and hyphens")
		}
	}
	return clean, nil
}

// ValidateForOS checks that every step is valid in the bracket sequence DSL
// for the target operating system.
func ValidateForOS(sequence string, osName string) error {
	steps, err := hid.ParseSequenceForOS(sequence, osName)
	if err != nil {
		return err
	}
	if len(steps) == 0 {
		return errors.New("combo has no steps")
	}
	isMac := NormalizeOSDefault(osName) == OSMacOS
	for _, step := range steps {
		if step.Payload != "" || step.Raw != "" || step.Mouse != nil || step.Delay > 0 {
			continue
		}
		if step.Text != "" {
			for _, r := range step.Text {
				if r < 0x20 || r > 0x7E {
					return fmt.Errorf("typed text supports printable ASCII only (found %q)", r)
				}
			}
			continue
		}
		for _, token := range strings.Split(step.Combo, "+") {
			trimmed := strings.TrimSpace(token)
			if !isMac && isMacAlias(trimmed) {
				return fmt.Errorf("%q is a macOS key name; use a Windows key such as win, ctrl or alt", trimmed)
			}
			if !hid.IsWindowsKeyToken(trimmed) && !(isMac && isMacAlias(trimmed)) {
				return fmt.Errorf("unknown key %q", trimmed)
			}
		}
	}
	return nil
}

func isMacAlias(token string) bool {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "cmd", "command", "super", "meta", "option", "opt":
		return true
	}
	return false
}

// FindPayload resolves a payload reference case-insensitively, including the
// legacy aliases the phone resolves.
func FindPayload(list []Payload, name string) (Payload, bool) {
	clean := strings.TrimSpace(name)
	for _, p := range list {
		if strings.EqualFold(p.Name, clean) {
			return p, true
		}
	}
	if strings.EqualFold(clean, "sleep") || strings.EqualFold(clean, "sleep_windows") {
		for _, p := range list {
			if strings.EqualFold(p.Name, "WIN_SLEEP") || strings.EqualFold(p.Name, "sleep_windows") {
				return p, true
			}
		}
	}
	if strings.EqualFold(clean, "playpause") || strings.EqualFold(clean, "play_pause") {
		for _, p := range list {
			if strings.EqualFold(p.Name, "PLAY_PAUSE") || strings.EqualFold(p.Name, "play_pause") {
				return p, true
			}
		}
	}
	return Payload{}, false
}
