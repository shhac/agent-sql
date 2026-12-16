package config

import (
	"encoding/json"
	"strings"
)

// Settings holds persistent configuration settings.
type Settings struct {
	Defaults   *DefaultsSettings   `json:"defaults,omitempty"`
	Query      *QuerySettings      `json:"query,omitempty"`
	Truncation *TruncationSettings `json:"truncation,omitempty"`
}

// DefaultsSettings holds default output settings.
type DefaultsSettings struct {
	Limit  *int   `json:"limit,omitempty"`
	Format string `json:"format,omitempty"`
}

// QuerySettings holds query execution settings.
type QuerySettings struct {
	Timeout *int `json:"timeout,omitempty"`
	MaxRows *int `json:"maxRows,omitempty"`
	// Format is the default output format for query commands (the csv-capable
	// class); it falls back to DefaultsSettings.Format when unset.
	Format string `json:"format,omitempty"`
}

// TruncationSettings holds string truncation settings.
type TruncationSettings struct {
	MaxLength *int `json:"maxLength,omitempty"`
}

// SettingDef describes one setting: its key, what it accepts, and the value
// that applies when nothing is stored. It is the only place a default is
// written down; `config list-keys` prints this table and the readers below
// fall back to it.
type SettingDef struct {
	Key         string
	Description string
	Default     any
	Min, Max    int
	Allowed     []string
}

// IsNumber reports whether the setting holds an integer rather than one of a
// fixed set of strings.
func (d SettingDef) IsNumber() bool { return d.Allowed == nil }

const (
	KeyDefaultsFormat      = "defaults.format"
	KeyDefaultsLimit       = "defaults.limit"
	KeyQueryFormat         = "query.format"
	KeyQueryTimeout        = "query.timeout"
	KeyQueryMaxRows        = "query.maxRows"
	KeyTruncationMaxLength = "truncation.maxLength"
)

// SettingDefs lists every setting, in the order `config list-keys` shows them.
var SettingDefs = []SettingDef{
	{Key: KeyDefaultsFormat, Description: "Default output format (all commands)", Default: "jsonl", Allowed: []string{"jsonl", "json", "yaml"}},
	{Key: KeyDefaultsLimit, Description: "Default row limit for queries", Default: 20, Min: 1, Max: 1000},
	{Key: KeyQueryFormat, Description: "Default output format for query commands (overrides defaults.format there)", Default: "jsonl", Allowed: []string{"jsonl", "json", "yaml", "csv"}},
	{Key: KeyQueryTimeout, Description: "Query timeout in milliseconds", Default: 30000, Min: 1000, Max: 300000},
	{Key: KeyQueryMaxRows, Description: "Maximum rows per query", Default: 10000, Min: 1, Max: 10000},
	{Key: KeyTruncationMaxLength, Description: "String truncation threshold", Default: 200, Min: 50, Max: 100000},
}

// FindSetting returns the definition for key.
func FindSetting(key string) (SettingDef, bool) {
	for _, def := range SettingDefs {
		if def.Key == key {
			return def, true
		}
	}
	return SettingDef{}, false
}

// Limit is the row limit a query uses when --limit is not given.
func (s Settings) Limit() int {
	if s.Defaults != nil {
		return intOr(s.Defaults.Limit, KeyDefaultsLimit)
	}
	return defaultInt(KeyDefaultsLimit)
}

// MaxRows is the most rows one query may return.
func (s Settings) MaxRows() int {
	if s.Query != nil {
		return intOr(s.Query.MaxRows, KeyQueryMaxRows)
	}
	return defaultInt(KeyQueryMaxRows)
}

// TimeoutMS is how long a command may run when --timeout is not given.
func (s Settings) TimeoutMS() int {
	if s.Query != nil {
		return intOr(s.Query.Timeout, KeyQueryTimeout)
	}
	return defaultInt(KeyQueryTimeout)
}

// TruncationMaxLength is the string length past which a value is cut.
func (s Settings) TruncationMaxLength() int {
	if s.Truncation != nil {
		return intOr(s.Truncation.MaxLength, KeyTruncationMaxLength)
	}
	return defaultInt(KeyTruncationMaxLength)
}

func intOr(stored *int, key string) int {
	if stored != nil {
		return *stored
	}
	return defaultInt(key)
}

func defaultInt(key string) int {
	def, _ := FindSetting(key)
	n, _ := def.Default.(int)
	return n
}

// GetSetting reads a dotted config key (e.g. "query.timeout").
func GetSetting(key string) any {
	cfg := Read()
	parts := strings.Split(key, ".")
	var current any = settingsToMap(cfg.Settings)
	for _, part := range parts {
		m, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = m[part]
	}
	return current
}

// UpdateSetting writes a dotted config key.
func UpdateSetting(key string, value any) error {
	return update(func(cfg *Config) error {
		parts := strings.Split(key, ".")
		m := settingsToMap(cfg.Settings)
		parent := m
		for _, part := range parts[:len(parts)-1] {
			child, ok := parent[part].(map[string]any)
			if !ok {
				child = make(map[string]any)
				parent[part] = child
			}
			parent = child
		}
		parent[parts[len(parts)-1]] = value
		cfg.Settings = mapToSettings(m)
		return nil
	})
}

// ResetSettings clears all settings to defaults.
func ResetSettings() error {
	return update(func(cfg *Config) error {
		cfg.Settings = Settings{}
		return nil
	})
}

func settingsToMap(s Settings) map[string]any {
	data, _ := json.Marshal(s)
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	if m == nil {
		m = make(map[string]any)
	}
	return m
}

func mapToSettings(m map[string]any) Settings {
	data, _ := json.Marshal(m)
	var s Settings
	_ = json.Unmarshal(data, &s)
	return s
}
