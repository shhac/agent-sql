package config

import "testing"

func intPtr(n int) *int { return &n }

// Each reader falls back to the table's default, so the number `config
// list-keys` prints is the number that applies.
func TestSettingsFallBackToTheTableDefault(t *testing.T) {
	stored := Settings{
		Defaults:   &DefaultsSettings{Limit: intPtr(7)},
		Query:      &QuerySettings{Timeout: intPtr(1500), MaxRows: intPtr(42)},
		Truncation: &TruncationSettings{MaxLength: intPtr(99)},
	}
	tests := []struct {
		key       string
		read      func(Settings) int
		whenSet   int
		whenUnset int
	}{
		{KeyDefaultsLimit, Settings.Limit, 7, 20},
		{KeyQueryMaxRows, Settings.MaxRows, 42, 10000},
		{KeyQueryTimeout, Settings.TimeoutMS, 1500, 30000},
		{KeyTruncationMaxLength, Settings.TruncationMaxLength, 99, 200},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if got := tt.read(stored); got != tt.whenSet {
				t.Errorf("stored: got %d, want %d", got, tt.whenSet)
			}
			for name, empty := range map[string]Settings{
				"nothing stored":  {},
				"section, no key": {Defaults: &DefaultsSettings{}, Query: &QuerySettings{}, Truncation: &TruncationSettings{}},
			} {
				if got := tt.read(empty); got != tt.whenUnset {
					t.Errorf("%s: got %d, want the default %d", name, got, tt.whenUnset)
				}
			}
			def, ok := FindSetting(tt.key)
			if !ok || def.Default != tt.whenUnset {
				t.Errorf("table default = %v, want %d", def.Default, tt.whenUnset)
			}
		})
	}
}

func TestEverySettingDeclaresWhatItAccepts(t *testing.T) {
	for _, def := range SettingDefs {
		if def.IsNumber() {
			if n, ok := def.Default.(int); !ok || n < def.Min || n > def.Max {
				t.Errorf("%s: default %v is outside %d-%d", def.Key, def.Default, def.Min, def.Max)
			}
			continue
		}
		if s, ok := def.Default.(string); !ok || len(def.Allowed) == 0 || !contains(def.Allowed, s) {
			t.Errorf("%s: default %v is not one of %v", def.Key, def.Default, def.Allowed)
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
