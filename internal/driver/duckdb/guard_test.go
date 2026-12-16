package duckdb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
)

func TestRejectShellCommand(t *testing.T) {
	tests := []struct {
		name    string
		sql     string
		refused bool
	}{
		{"plain select", "SELECT 1", false},
		{"decimal at the start of a line", "SELECT\n.5 AS half", false},
		{"dot inside a line", "SELECT t.a FROM t", false},
		{"trailing dot continues on the next line", "SELECT t.\na FROM t", false},
		{"shell at the start", ".shell echo x", true},
		{"abbreviated", ".sh echo x", true},
		{"system", ".system echo x", true},
		{"output redirect", ".output /tmp/x\nSELECT 1", true},
		{"read a script", ".read /tmp/x.sql", true},
		{"leading whitespace", "  \t.shell echo x", true},
		{"after a statement", "SELECT 1;\n.shell echo x", true},
		{"after a carriage return", "SELECT 1;\r.shell echo x", true},
		{"after a comment line", "-- note\n.shell echo x", true},
		{"indented on a later line", "SELECT 1;\n   .once |cat", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := rejectShellCommand(tt.sql)
			if !tt.refused {
				if err != nil {
					t.Fatalf("refused SQL: %v", err)
				}
				return
			}
			var qerr *errors.QueryError
			if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByAgent {
				t.Fatalf("err = %v, want an agent-fixable refusal", err)
			}
		})
	}
}

// The refusal has to hold against the real CLI, in read and in write mode: a
// dot-command that reached it would run as an OS command.
func TestShellCommandNeverReachesTheCLI(t *testing.T) {
	if _, err := exec.LookPath(findBin()); err != nil {
		t.Skip("duckdb CLI not installed")
	}
	ctx := context.Background()
	conn, err := Connect(ctx, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "marker")

	for _, write := range []bool{false, true} {
		for _, sql := range []string{
			".shell touch " + marker,
			".sh touch " + marker,
			".system touch " + marker,
			"SELECT 1;\n.shell touch " + marker,
			".output " + marker + "\nSELECT 1;",
		} {
			if _, err := conn.Query(ctx, sql, driver.QueryOpts{Write: write}); err == nil {
				t.Errorf("write=%v: %q was accepted", write, sql)
			}
			if _, statErr := os.Stat(marker); statErr == nil {
				t.Fatalf("write=%v: %q ran: it created the marker file", write, sql)
			}
		}
	}
}
