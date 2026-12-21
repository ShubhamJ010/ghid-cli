// Package cache keeps a local read-only mirror of the Android app library for
// offline reads and dry-runs. The phone is the source of truth; this package
// never writes combos or payloads back to it.
package cache

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShubhamJ010/ghid-cli/internal/library"
)

type Meta struct {
	DeviceSerial string `json:"device_serial"`
	SyncedAt     string `json:"synced_at"`
}

type Store struct {
	Dir string
}

func NewStore(dir string) *Store {
	if strings.TrimSpace(dir) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			dir = filepath.Join(".config", "ghid", "cache")
		} else {
			dir = filepath.Join(home, ".config", "ghid", "cache")
		}
	}
	return &Store{Dir: dir}
}

func (s *Store) LoadCombos() ([]library.Combo, error) {
	var list []library.Combo
	if err := s.readList("combos.json", &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []library.Combo{}
	}
	for i := range list {
		list[i].OS = library.NormalizeOSDefault(list[i].OS)
	}
	return list, nil
}

func (s *Store) LoadPayloads() ([]library.Payload, error) {
	var list []library.Payload
	if err := s.readList("payloads.json", &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []library.Payload{}
	}
	return list, nil
}

func (s *Store) LoadMeta() Meta {
	var meta Meta
	data, err := os.ReadFile(filepath.Join(s.Dir, "meta.json"))
	if err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	return meta
}

// SaveMirror parses the JSON snapshots read from the phone, stores them and
// stamps the cache metadata.
func (s *Store) SaveMirror(combosRaw, payloadsRaw []byte, deviceSerial string) ([]library.Combo, []library.Payload, error) {
	combos := []library.Combo{}
	payloads := []library.Payload{}
	if err := json.Unmarshal(combosRaw, &combos); err != nil {
		return nil, nil, fmt.Errorf("parse android combos mirror: %w", err)
	}
	if err := json.Unmarshal(payloadsRaw, &payloads); err != nil {
		return nil, nil, fmt.Errorf("parse android payloads mirror: %w", err)
	}
	if combos == nil {
		combos = []library.Combo{}
	}
	if payloads == nil {
		payloads = []library.Payload{}
	}
	for i := range combos {
		combos[i].OS = library.NormalizeOSDefault(combos[i].OS)
	}
	if err := s.writeJSON("combos.json", combos); err != nil {
		return combos, payloads, err
	}
	if err := s.writeJSON("payloads.json", payloads); err != nil {
		return combos, payloads, err
	}
	meta := Meta{
		DeviceSerial: deviceSerial,
		SyncedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	_ = s.writeJSON("meta.json", meta)
	return combos, payloads, nil
}

// AgeSeconds reports how old the cache stamp is. A missing or unreadable stamp
// returns -1.
func (s *Store) AgeSeconds() int64 {
	meta := s.LoadMeta()
	if meta.SyncedAt == "" {
		return -1
	}
	t, err := time.Parse(time.RFC3339, meta.SyncedAt)
	if err != nil {
		return -1
	}
	return int64(time.Since(t).Seconds())
}

func (s *Store) readList(name string, out any) error {
	data, err := os.ReadFile(filepath.Join(s.Dir, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (s *Store) writeJSON(name string, value any) error {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.Dir, name), data, 0600)
}
