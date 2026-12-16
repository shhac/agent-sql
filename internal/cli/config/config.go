package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	libcli "github.com/shhac/lib-agent-cli/cli"
	agentout "github.com/shhac/lib-agent-output"

	"github.com/shhac/agent-sql/internal/cli/shared"
	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/output"
)

const usageText = `config — Manage CLI settings

COMMANDS:
  config get <key>              Get a config value
  config set <key> <value>      Set a config value
  config reset                  Reset all settings to defaults
  config list-keys              List all valid keys with defaults and ranges

KEYS:
  defaults.format        (jsonl)   Default output format, all commands [jsonl, json, yaml]
  defaults.limit         (20)      Default row limit for queries [1-1000]
  query.format           (jsonl)   Default format for query commands [jsonl, json, yaml, csv];
                                   overrides defaults.format there
  query.timeout          (30000)   Query timeout in ms [1000-300000]
  query.maxRows          (10000)   Maximum rows per query [1-10000]
  truncation.maxLength   (200)     String truncation threshold [50-100000]

EXAMPLES:
  agent-sql config set defaults.limit 50
  agent-sql config get query.timeout
  agent-sql config reset
`

func validKeyNames() string {
	names := make([]string, len(config.SettingDefs))
	for i, def := range config.SettingDefs {
		names[i] = def.Key
	}
	return strings.Join(names, ", ")
}

// Register adds the config command group to root. globals provides access to
// the root persistent flags (e.g. --format) so config get can honour them.
func Register(root *cobra.Command, globals func() *shared.GlobalFlags) {
	cfg := &cobra.Command{
		Use:   "config",
		Short: "Manage CLI settings",
	}
	libcli.HandleUnknownCommand(cfg, "run 'agent-sql config usage' to see the available commands")

	registerGet(cfg, globals)
	registerSet(cfg, globals)
	registerReset(cfg, globals)
	registerListKeys(cfg, globals)

	shared.RegisterUsage(cfg, "config", usageText)

	root.AddCommand(cfg)
}

func registerGet(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	get := &cobra.Command{
		Use:   "get <key>...",
		Short: "Get one or more config values",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			g := globals()
			resolver := func(key string) (any, error) {
				if _, ok := config.FindSetting(key); !ok {
					return nil, agentout.Newf(agentout.FixableByAgent,
						"no setting %q; valid keys: %s", key, validKeyNames())
				}
				value := config.GetSetting(key)
				return map[string]any{"key": key, "value": value}, nil
			}
			return libcli.EntityGet(cmd.OutOrStdout(), g.Format, args, resolver)
		},
	}
	parent.AddCommand(get)
}

func registerSet(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	set := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a config value",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, rawValue := args[0], args[1]
			def, ok := config.FindSetting(key)
			if !ok {
				return fmt.Errorf("unknown key: %q. Valid keys: %s", key, validKeyNames())
			}

			value, err := parseConfigValue(def, rawValue)
			if err != nil {
				return err
			}

			if err := config.UpdateSetting(key, value); err != nil {
				return err
			}

			output.PrintResult(globals().Format, map[string]any{"ok": true, "key": key, "value": value}, true)
			return nil
		},
	}
	parent.AddCommand(set)
}

func registerReset(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	reset := &cobra.Command{
		Use:   "reset",
		Short: "Reset all settings to defaults",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := config.ResetSettings(); err != nil {
				return err
			}
			output.PrintResult(globals().Format, map[string]any{"ok": true, "message": "Settings reset to defaults"}, true)
			return nil
		},
	}
	parent.AddCommand(reset)
}

func registerListKeys(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	listKeys := &cobra.Command{
		Use:   "list-keys",
		Short: "List all valid config keys with defaults",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			keys := make([]any, 0, len(config.SettingDefs))
			for _, def := range config.SettingDefs {
				keys = append(keys, keyRecord(def))
			}
			output.PrintList(globals().Format, keys, nil, true)
			return nil
		},
	}
	parent.AddCommand(listKeys)
}

func keyRecord(def config.SettingDef) map[string]any {
	record := map[string]any{"key": def.Key, "default": def.Default, "description": def.Description}
	if !def.IsNumber() {
		record["type"] = "string"
		record["allowed_values"] = def.Allowed
		return record
	}
	record["type"] = "number"
	record["min"] = def.Min
	record["max"] = def.Max
	return record
}

func parseConfigValue(def config.SettingDef, raw string) (any, error) {
	if !def.IsNumber() {
		if !slices.Contains(def.Allowed, raw) {
			return nil, fmt.Errorf("%q must be one of: %s. Got: %q", def.Key, strings.Join(def.Allowed, ", "), raw)
		}
		return raw, nil
	}

	num, err := strconv.Atoi(raw)
	if err != nil {
		return nil, fmt.Errorf("%q must be an integer. Got: %q", def.Key, raw)
	}
	if num < def.Min {
		return nil, fmt.Errorf("%q minimum is %d. Got: %d", def.Key, def.Min, num)
	}
	if num > def.Max {
		return nil, fmt.Errorf("%q maximum is %d. Got: %d", def.Key, def.Max, num)
	}
	return num, nil
}
