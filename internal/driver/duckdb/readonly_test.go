package duckdb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shhac/agent-sql/internal/driver"
)

func readOnlyFixture(t *testing.T) (driver.Connection, string) {
	t.Helper()
	if _, err := exec.LookPath(findBin()); err != nil {
		t.Skip("duckdb CLI not installed")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	db := filepath.Join(dir, "base.duckdb")
	seed := "CREATE TABLE t AS SELECT 1 AS a; COPY t TO '" + filepath.Join(dir, "in.csv") + "'"
	if out, err := exec.Command(findBin(), db, "-c", seed).CombinedOutput(); err != nil {
		t.Fatalf("seed: %v: %s", err, out)
	}
	conn, err := Connect(context.Background(), Opts{Path: db, Readonly: true})
	if err != nil {
		t.Fatal(err)
	}
	return conn, dir
}

func TestReadOnlyRefusesEverythingThatWritesAFile(t *testing.T) {
	conn, dir := readOnlyFixture(t)
	target := filepath.Join(dir, "written")

	tests := []struct{ name, sql string }{
		{"copy query to file", "COPY (SELECT 1) TO '" + target + "'"},
		{"copy table to file", "COPY t TO '" + target + "'"},
		{"export database", "EXPORT DATABASE '" + target + "'"},
		{"query log setting", "SET log_query_path='" + target + "'; SELECT 1"},
		{"persistent secret", "CREATE PERSISTENT SECRET s (TYPE http, BEARER_TOKEN 'x')"},
		{"logging table function", "SELECT * FROM enable_logging(storage:='file', storage_path:='" + target + "'); SELECT 1"},
		{"write after a select", "SELECT 1; COPY t TO '" + target + "'"},
		{"write after a comment", "/* x */ COPY t TO '" + target + "'"},
		{"explain analyze of a write", "EXPLAIN ANALYZE COPY t TO '" + target + "'"},
		{"explain then a write", "EXPLAIN SELECT 1; COPY t TO '" + target + "'"},
		{"attach", "ATTACH '" + target + "'"},
		{"pragma", "PRAGMA copy_database('base', 'memory')"},
		{"create table", "CREATE TABLE x AS SELECT 1"},
		{"insert", "INSERT INTO t VALUES (2)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := conn.Query(context.Background(), tt.sql, driver.QueryOpts{}); err == nil {
				t.Errorf("%q was accepted", tt.sql)
			}
			if _, err := os.Stat(target); err == nil {
				t.Fatalf("%q wrote %s", tt.sql, target)
			}
			secrets, _ := filepath.Glob(filepath.Join(dir, ".duckdb", "stored_secrets", "*"))
			if len(secrets) > 0 {
				t.Fatalf("%q stored a secret: %v", tt.sql, secrets)
			}
		})
	}
}

func TestReadOnlyStillReads(t *testing.T) {
	conn, dir := readOnlyFixture(t)

	tests := []struct {
		name, sql string
		rows      int
	}{
		{"select", "SELECT a FROM t", 1},
		{"from first", "FROM t", 1},
		{"cte", "WITH x AS (SELECT 1 AS n) SELECT * FROM x", 1},
		{"values", "VALUES (1), (2)", 2},
		{"describe", "DESCRIBE t", 1},
		{"show tables", "SHOW TABLES", 1},
		{"summarize", "SUMMARIZE t", 1},
		{"file reader", "SELECT * FROM read_csv('" + filepath.Join(dir, "in.csv") + "')", 1},
		{"pragma as select", "SELECT name FROM pragma_table_info('t')", 1},
		{"quoted keyword", "SELECT 'COPY t TO ''x''' AS s", 1},
		{"two selects", "SELECT 1 AS a; SELECT 2 AS a", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := conn.Query(context.Background(), tt.sql, driver.QueryOpts{})
			if err != nil {
				t.Fatalf("%q refused: %v", tt.sql, err)
			}
			if len(res.Rows) != tt.rows {
				t.Errorf("%q returned %d rows, want %d", tt.sql, len(res.Rows), tt.rows)
			}
		})
	}
}

func TestReadOnlyAllowsExplainOfARead(t *testing.T) {
	conn, _ := readOnlyFixture(t)
	for _, sql := range []string{
		"EXPLAIN SELECT a FROM t",
		"explain analyze SELECT a FROM t",
		"  EXPLAIN\nANALYZE\nFROM t",
	} {
		if err := conn.(*duckdbConn).requireReadOnly(context.Background(), sql); err != nil {
			t.Errorf("%q refused: %v", sql, err)
		}
	}
}

func TestReadOnlyReportsSyntaxErrorsAsSuch(t *testing.T) {
	conn, _ := readOnlyFixture(t)
	_, err := conn.Query(context.Background(), "SELEC 1", driver.QueryOpts{})
	if err == nil || !strings.Contains(err.Error(), "Parser Error") {
		t.Fatalf("want a parser error, got %v", err)
	}
}

func TestWriteModeKeepsFileWritesAndSettings(t *testing.T) {
	if _, err := exec.LookPath(findBin()); err != nil {
		t.Skip("duckdb CLI not installed")
	}
	dir := t.TempDir()
	conn, err := Connect(context.Background(), Opts{Path: filepath.Join(dir, "w.duckdb")})
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "out.csv")
	write := driver.QueryOpts{Write: true}
	if _, err := conn.Query(context.Background(), "COPY (SELECT 1 AS a) TO '"+target+"'", write); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("COPY with --write wrote nothing: %v", err)
	}
	res, err := conn.Query(context.Background(), "SET threads=1; SELECT 1 AS a", write)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("SET then SELECT with --write: rows=%v err=%v", res, err)
	}
}

func TestConfigLock(t *testing.T) {
	tests := []struct {
		name string
		opts map[string]string
		want string
	}{
		{"no options", nil, "SET lock_configuration=true; "},
		{"unrelated option", map[string]string{"threads": "2"}, "SET lock_configuration=true; "},
		{"connection unlocks", map[string]string{"lock_configuration": "false"}, "SET lock_configuration=true; "},
		{"connection already locks", map[string]string{"Lock_Configuration": " TRUE "}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := configLock(tt.opts); got != tt.want {
				t.Errorf("configLock = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestErrorsStayReadableUnderAnAgentEnvironment(t *testing.T) {
	conn, _ := readOnlyFixture(t)
	t.Setenv("AI_AGENT", "test")
	_, err := conn.Query(context.Background(), "SELECT * FROM missing_table", driver.QueryOpts{})
	if err == nil || !strings.HasPrefix(err.Error(), "Catalog Error") {
		t.Fatalf("want a plain catalog error, got %v", err)
	}
}
