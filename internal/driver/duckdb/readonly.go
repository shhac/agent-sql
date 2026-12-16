package duckdb

import (
	"context"
	"os/exec"
	"regexp"
	"strings"

	"github.com/shhac/agent-sql/internal/errors"
)

var explainPrefix = regexp.MustCompile(`(?i)^\s*EXPLAIN(\s+ANALYZE)?\s+`)

// requireReadOnly refuses anything but SELECT-shaped statements.
//
// `-readonly` protects the database file and nothing else: COPY ... TO,
// EXPORT DATABASE, SET log_query_path and CREATE PERSISTENT SECRET all write
// to the filesystem on a read-only database, and DuckDB has no setting that
// permits reading files while forbidding writing them. A list of forbidden
// keywords would always be one statement behind, so DuckDB's own parser
// decides: json_serialize_sql accepts SELECT, FROM, WITH, VALUES, DESCRIBE,
// SHOW and SUMMARIZE and rejects every other statement, anywhere in the input.
//
// EXPLAIN is not SELECT-shaped to the parser, so what it explains is checked
// instead. EXPLAIN ANALYZE runs the statement, which is why the remainder must
// pass rather than being waved through.
func (c *duckdbConn) requireReadOnly(ctx context.Context, sql string) error {
	if err := rejectShellCommand(sql); err != nil {
		return err
	}
	statement := explainPrefix.ReplaceAllString(sql, "")
	probe := "SELECT j->>'error' AS failed, j->>'error_type' AS kind, j->>'error_message' AS message " +
		"FROM (SELECT json_serialize_sql('" + strings.ReplaceAll(statement, "'", "''") + "') AS j)"

	out, err := exec.CommandContext(ctx, c.bin, append(c.baseArgs(), "-c", probe)...).Output()
	if err != nil {
		return errors.New("DuckDB could not check that the statement is read-only.", errors.FixableByHuman).
			WithHint("The check runs json_serialize_sql in the duckdb CLI. Upgrade the CLI if it lacks that function.")
	}
	rows, err := parseNDJSON(string(out))
	if err != nil || len(rows) != 1 {
		return errors.New("DuckDB could not check that the statement is read-only.", errors.FixableByHuman)
	}
	if rows[0]["failed"] == "false" {
		return nil
	}

	message, _ := rows[0]["message"].(string)
	if rows[0]["kind"] != "not implemented" {
		return errors.New("Parser Error: "+message, errors.FixableByAgent)
	}
	return errors.New(
		"Statement blocked: without --write DuckDB runs only SELECT, FROM, WITH, VALUES, DESCRIBE, SHOW, SUMMARIZE and EXPLAIN of those.",
		errors.FixableByHuman,
	).WithHint("Every statement in the input must be one of those. PRAGMA and CALL have SELECT forms (SELECT * FROM pragma_table_info('t')); settings and extensions belong on the connection (--option). " + errors.HintReadOnly)
}
