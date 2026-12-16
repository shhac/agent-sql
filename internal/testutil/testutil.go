// Package testutil holds helpers shared by tests across packages.
package testutil

import (
	"testing"

	"github.com/shhac/agent-sql/internal/config"
)

// IsolateConfig points config and credential storage at a fresh temp
// directory and turns the OS keychain off for the test. Without the opt-out a
// test that stores a credential writes it to the developer's real keychain,
// under the same service as their real credentials.
func IsolateConfig(t *testing.T) string {
	t.Helper()
	t.Setenv("AGENT_SQL_NO_KEYCHAIN", "1")
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	return dir
}
