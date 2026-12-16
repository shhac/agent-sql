package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

const usageText = `agent-sql — Read-only-by-default SQL CLI for AI agents (NDJSON output)

Supports PostgreSQL, CockroachDB, MySQL, MariaDB, SQLite, DuckDB, Snowflake, and MSSQL.
Output formats: NDJSON (default), JSON, YAML, CSV.

AD-HOC USAGE (zero setup):
  agent-sql run -c ./data.db "SELECT * FROM users"                     # SQLite file path
  agent-sql run -c postgres://user:pass@host/db "SELECT 1"            # PostgreSQL URL
  agent-sql run -c cockroachdb://user:pass@host:26257/db "SELECT 1"   # CockroachDB URL
  agent-sql run -c mysql://user:pass@host/db "SELECT 1"               # MySQL URL
  agent-sql run -c mariadb://user:pass@host/db "SELECT 1"             # MariaDB URL
  agent-sql run -c ./analytics.duckdb "SELECT * FROM events"          # DuckDB file path
  agent-sql run -c duckdb:// "SELECT * FROM 'data.parquet'"           # DuckDB in-memory
  agent-sql run -c snowflake://acct/db/schema?warehouse=WH "SELECT 1" # Snowflake URL
  agent-sql run -c mssql://user:pass@host/db "SELECT 1"               # MSSQL URL
  agent-sql schema tables -c ./mydb.sqlite                             # schema from file

  Driver-specific options pass through via URL query string:
  agent-sql run -c 'postgres://h/d?sslmode=require' "SELECT 1"
  agent-sql run -c 'mysql://h/d?parseTime=true&tls=skip-verify' "SELECT 1"

NAMED CONNECTIONS (human-only setup):
  credential add <alias> --username <u> --password <p> [--write]
  credential add <alias> [--username <u>] [--write] --form    # native popup, LLM never sees secret
  connection add <alias> [connection-string] [--credential <name>] [--driver --host --port --database --path --url] [--option k=v]
  connection test [alias]

COMMANDS:
  credential add|remove|list                           Manage stored credentials (set up first)
  credential add <alias> --kind snowflake-oauth --account <a>   Snowflake browser login, no stored secret
  credential login|logout <alias>                      Human-only: log in / forget the session
  connection add|remove|update|list|test|set-default   Manage SQL connections
  config get <key>... [multi: 1..N keys, NDJSON default, @unresolved for unknown keys]
  config set|reset|list-keys                           Persistent settings

  run "<sql>" [--limit] [--write] [--compact]          Execute SQL (top-level alias)
  query run "<sql>" [--limit] [--write] [--compact]    Execute SQL
  query sample <table> [--limit] [--where]             Sample rows
  query explain "<sql>" [--analyze]                    EXPLAIN a query
  query count <table> [--where]                        Count rows

  schema tables [--include-system]                     List tables
  schema describe <table> [--detailed]                  Columns, types, nullability
  schema indexes [table]                               Index details
  schema constraints [table] [--type]                  PKs, FKs, unique, check
  schema search <pattern>                              Search table/column names
  schema dump [--tables] [--include-system]            Full schema dump

GLOBAL FLAGS: -c <connection> (alias, file path, or URL), --format jsonl|json|yaml (csv on query commands), --expand <fields>, --full, --compact (-C), --timeout <ms>, --color auto|always|never, -d/--debug (log [debug] connection + query to stderr)

CONNECTION: -c flag > AGENT_SQL_CONNECTION env > config default.
  -c accepts connection aliases, file paths (./data.db, ./analytics.duckdb), or URLs.
  PG, CockroachDB, MySQL, MariaDB, MSSQL, and Snowflake require a stored credential for named connections.
  SQLite and DuckDB use file paths (credential optional).

SAFETY: Read-only by default. Use --write to opt in to writes.

LLM SECRET SAFETY: Never put a user-pasted password into --password. Instruct the
  user to run "credential add <name> [--username <u>] --form" themselves — a native
  OS dialog pops up on their screen and the secret never enters the LLM context.

OUTPUT: NDJSON to stdout (default) — one JSON object per line, no envelope.
  Each row: {"col": val, ..., "@truncated": null}. Last line when more rows:
  {"@pagination": {"has_more": true, "row_count": N, "hint": "..."}}.
  Lists (schema tables/indexes/constraints, connection/credential list, config
  list-keys) are also NDJSON records by default; --format json/yaml wraps them
  in a {"data": [...]} envelope. Receipts are one JSON line (pretty with --format json).
  Errors always JSON to stderr: { "error": "...", "fixable_by": "agent"|"human"|"retry", "hint": "..." } AND exit 1.
  Non-fatal advisories are structured {"notice": "...", "hint": "..."} lines on stderr.
  Success exits 0. Shell "agent-sql ... && echo ok" reflects actual outcome.

DETAIL: Run "<command> usage" for per-command docs.
`

func registerUsageCommand(root *cobra.Command) {
	usage := &cobra.Command{
		Use:   "usage",
		Short: "Print concise documentation (LLM-optimized)",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Print(usageText)
		},
	}
	root.AddCommand(usage)
}
