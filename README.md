# agent-sql

Read-only-by-default SQL CLI for AI agents.

- **Structured output** -- JSONL to stdout by default, errors to stderr as JSON
- **LLM-optimized** -- `agent-sql usage` prints concise docs for agent consumption
- **Read-only by default** -- write access requires explicit opt-in per credential and per query
- **Defense in depth** -- driver-level, parser-level, and credential-level enforcement layers
- **PostgreSQL, CockroachDB, MySQL, MariaDB, SQLite, DuckDB, Snowflake, and MSSQL** -- eight drivers, one interface
- **Single binary** -- compiled Go binary, no runtime dependencies (DuckDB requires `duckdb` CLI installed separately)

## Installation

```bash
brew install shhac/tap/agent-sql
```

### Other options

Download a binary from [GitHub releases](https://github.com/shhac/agent-sql/releases), or install via `go install`:

```bash
go install github.com/shhac/agent-sql/cmd/agent-sql@latest
```

This installs a binary with version set to `dev`. For a version-stamped build, clone and build with ldflags:

```bash
# Requires Go 1.22+
# Binary is placed in $GOPATH/bin (or $GOBIN if set)
```

Or clone and build with goreleaser:

```bash
git clone https://github.com/shhac/agent-sql.git
cd agent-sql
make build
```

### Claude Code / AI agent skill

```bash
npx skills add shhac/agent-skills --skill agent-sql --global
```

Installs the `agent-sql` skill globally so Claude Code (and other AI agents) can discover and use it automatically. It ships from [`shhac/agent-skills`](https://github.com/shhac/agent-skills) — the whole family's skills in one repo, so `npx skills update` checks a single source no matter how many you use. Want several at once? Run `npx skills add shhac/agent-skills --global` and pick from the list.

## Quick start

### 1. Connect

The `-c` flag accepts file paths, connection URLs, or saved aliases:

```bash
# SQLite — just point at a file, no setup needed
agent-sql run -c ./data.db 'SELECT * FROM users'

# PostgreSQL / CockroachDB / MySQL — inline URL
agent-sql run -c postgres://user:pass@localhost/myapp 'SELECT * FROM users'
agent-sql run -c cockroachdb://user:pass@localhost:26257/myapp 'SELECT * FROM users'
agent-sql run -c mysql://user:pass@localhost/myapp 'SELECT * FROM orders'
agent-sql run -c mariadb://user:pass@localhost/myapp 'SELECT * FROM orders'

# DuckDB — file path or in-memory (requires duckdb CLI: brew install duckdb)
agent-sql run -c ./analytics.duckdb 'SELECT * FROM events'
agent-sql run -c duckdb:// "SELECT * FROM 'data/*.parquet'"

# Snowflake — inline URL + token via env var
AGENT_SQL_SNOWFLAKE_TOKEN=<pat> agent-sql run \
  -c 'snowflake://myorg-myaccount/MY_DB/PUBLIC?warehouse=COMPUTE_WH' 'SELECT 1'

# MSSQL / SQL Server
agent-sql run -c mssql://user:pass@localhost/myapp 'SELECT * FROM users'
agent-sql run -c sqlserver://user:pass@localhost/myapp 'SELECT * FROM users'

# Ad-hoc URLs accept driver-specific options as query-string params
# (sslmode for pg, parseTime/tls for mysql, encrypt for mssql, …)
agent-sql run -c 'postgres://user:pass@h/d?sslmode=require&application_name=foo' 'SELECT 1'
agent-sql run -c 'mysql://user:pass@h/d?parseTime=true&tls=skip-verify' 'SELECT 1'
```

For databases you use repeatedly, save a named connection. The second argument is a connection string — driver, host, port, and database are auto-detected:

```bash
# PostgreSQL — credential first, then connection with URL
agent-sql credential add pg-cred --username app --password secret
agent-sql connection add mydb postgres://localhost:5432/myapp --credential pg-cred

# MySQL
agent-sql credential add mysql-cred --username app --password secret
agent-sql connection add mydb mysql://localhost/myapp --credential mysql-cred

# MariaDB
agent-sql credential add mariadb-cred --username app --password secret
agent-sql connection add mydb mariadb://localhost/myapp --credential mariadb-cred

# SQLite — just a file path, no credential needed
agent-sql connection add local ./data.db

# DuckDB — file path, no credential needed (requires duckdb CLI)
agent-sql connection add analytics ./analytics.duckdb

# Driver-specific options: pass via URL query string or repeated --option flag.
# Pass-through to the driver -- unknown keys surface as the driver's own error
# at "connection test" time.
agent-sql connection add prod 'postgres://h/d?sslmode=require' --credential pg-cred
agent-sql connection add staging mysql://h/d --option parseTime=true --credential mysql-cred
agent-sql connection add local ./data.db --option _journal_mode=wal

# Snowflake — browser login (company SSO included), nothing long-lived stored.
# Account can look like orgname-accountname or account.region
agent-sql credential add sf-me --kind snowflake-oauth --account myorg-myaccount
agent-sql credential login sf-me     # a person runs this once; the session is kept in the OS keychain
agent-sql connection add sf-prod \
  "snowflake://myorg-myaccount/MY_DB/PUBLIC?warehouse=COMPUTE_WH&role=MY_ROLE" \
  --credential sf-me

# Snowflake — or a PAT as the password
agent-sql credential add sf-cred --form
agent-sql connection add sf-prod-pat \
  "snowflake://myorg-myaccount/MY_DB/PUBLIC?warehouse=COMPUTE_WH&role=MY_ROLE" \
  --credential sf-cred

# MSSQL / SQL Server
agent-sql credential add mssql-cred --username app --password secret
agent-sql connection add mydb mssql://localhost/myapp --credential mssql-cred

# Verify
agent-sql connection test
```

Flags (`--driver`, `--host`, `--port`, etc.) still work for explicit setup and override anything parsed from the connection string.

`connection add` and `connection update` reject URLs with embedded credentials (e.g. `postgres://user:pass@host/db`) — the config file is plaintext on disk, so secrets must live in the OS keychain via `credential add` and be referenced by `--credential <name>`.

### Snowflake browser login

A `snowflake-oauth` credential holds no secret. `credential login` opens a browser on Snowflake's own login page (so single sign-on through Okta, Entra, JumpCloud and the like just works), and agent-sql keeps the resulting session in the OS keychain: a ten-minute access token it refreshes by itself. Queries never prompt. When the session can no longer be refreshed they fail with `fixable_by: "human"` and the hint `agent-sql credential login <name>`.

- It uses Snowflake's built-in OAuth client for local applications (`SNOWFLAKE$LOCAL_APPLICATION`): no app registration, no client secret, no identity-provider configuration. Snowflake is rolling it out; an account without it shows an error page instead of a login.
- The credential is bound to the `--account` it was added with and refuses any other connection.
- `--role` limits the login to one role (`session:role:<ROLE>`); without it the user's default role applies.
- A host with no OS keychain cannot use it: a refresh token is never written to a file. Use a PAT there.
- `credential logout <name>` forgets the session; `credential list` shows `session: "logged in" | "logged out" | "unavailable"`.

### Secure credential entry (LLM-safe)

When an LLM is helping a non-technical user set up a credential, secrets pasted into chat end up in the model's context window. To avoid that, run `credential add` with `--form`:

```bash
agent-sql credential add pg-cred --username app --form
agent-sql credential add sf-cred --form              # Snowflake PAT
```

A native popup appears (macOS osascript, Linux zenity/kdialog, Windows Win32 dialog). The user types the secret directly into the OS — the LLM only sees a redacted JSON receipt:

```json
{"ok":true,"credential":"pg-cred","username":"app","writePermission":false,"storage":"keychain","hint":"..."}
```

If `--form` cannot run (SSH, headless CI), the CLI fails with `fixable_by="human"` and a hint pointing to the non-interactive `--password <secret>` flow for users who can run it locally.

Secrets go to the OS keychain when one is available, and to `credentials.json` in plaintext (with a notice) when none is. A locked keychain is not worked around: `credential add`, `credential remove`, and any command that needs the credential fail with `fixable_by="human"` until it is unlocked, rather than writing the secret to disk or sending a placeholder as the password.

### 2. Explore schema

```bash
agent-sql schema tables
agent-sql schema describe users
agent-sql schema indexes users
agent-sql schema constraints users
agent-sql schema search email
```

### 3. Query data

```bash
agent-sql run "SELECT * FROM users WHERE active = true" --limit 10
agent-sql query sample users --limit 5
agent-sql query count users --where "age >= 21"
agent-sql query explain "SELECT * FROM orders JOIN users ON orders.user_id = users.id"
```

## Command map

```text
agent-sql [-c <alias>] [--format jsonl|json|yaml] [--color auto|always|never] [--full] [--expand <fields>] [--timeout <ms>] [-d/--debug]
├── credential                                         # set up credentials first
│   ├── add <alias> --username <u> --password <p> [--write]
│   ├── remove <alias> [--force]
│   ├── list
│   └── usage
├── connection                                         # then create connections that reference them
│   ├── add <alias> [connection-string] [--credential <name>] [--driver --host --port ...]
│   ├── update <alias> [--credential <name>] [--no-credential] [--database <db>]
│   ├── remove <alias>
│   ├── list
│   ├── test [alias]
│   ├── set-default <alias>
│   └── usage
├── config
│   ├── get <key>...                                   # 1..N keys, NDJSON per key, @unresolved for unknown
│   ├── set <key> <value>
│   ├── reset
│   ├── list-keys
│   └── usage
├── schema
│   ├── tables [--include-system]
│   ├── describe <table> [--detailed]
│   ├── indexes [table]
│   ├── constraints [table] [--type]
│   ├── search <pattern>
│   ├── dump [--tables] [--include-system]
│   └── usage
├── query
│   ├── run "<sql>" [--limit] [--write] [--compact]
│   ├── sample <table> [--limit] [--where]
│   ├── explain "<sql>" [--analyze]
│   ├── count <table> [--where]
│   └── usage
├── run "<sql>" [--limit] [--write] [--compact]    # top-level alias for query run
└── usage                                           # LLM-optimized docs
```

Each command group has a `usage` subcommand for detailed, LLM-friendly documentation (e.g., `agent-sql query usage`). The top-level `agent-sql usage` gives a broad overview.

## Safety model

agent-sql is read-only by default with defense in depth:

| Layer | PostgreSQL / CockroachDB | MySQL / MariaDB | SQLite | DuckDB | Snowflake | MSSQL |
| --- | --- | --- | --- | --- | --- | --- |
| **Credential** | `--write` flag on `credential add` grants write permission | Same | Credential-less connections are read-only by default | Same as SQLite | Same as PG/MySQL | Same as PG/MySQL |
| **Query flag** | `--write` required on each write query | Same | Same | Same | Same | Same |
| **Statement guard** | Every query runs in a read-only transaction, behind a keyword guard that fails closed (pure Go, no parser dependency). CockroachDB uses the PG wire protocol and the same guard. | `START TRANSACTION READ ONLY` per query + protocol-level single-statement enforcement | N/A -- `SQLITE_OPEN_READONLY` is OS-level enforcement | DuckDB's own parser must accept every statement as SELECT-shaped (`SELECT`, `FROM`, `WITH`, `VALUES`, `DESCRIBE`, `SHOW`, `SUMMARIZE`, `EXPLAIN` of those); configuration locked; `-readonly` CLI flag on the database file. CLI dot-commands are always refused. File readers (`read_csv`, `read_text`, ...) are not restricted. | Client-side keyword allowlist + `MULTI_STATEMENT_COUNT=1` | Keyword-based read-only guard. Server-side `db_datareader` role recommended. |
| **Result cap** | `query.maxRows` (default 10,000) | Same | Same | Same | Same | Same |
| **Timeout** | `query.timeout` (default 30s), per-command `--timeout <ms>` | Same | Same | Same | Same | Same |

Write operations require both a credential with `writePermission` and the `--write` flag on the query itself. This two-gate design prevents accidental writes even when credentials allow them.

## Output

- Default output is JSONL to stdout -- one JSON object per line, no envelope. Use `--format json` or `--format yaml` for structured formats; `--format csv` on query commands only.
- Query results (`query run`, `query sample`): each line is `{"col": val, ..., "@truncated": null}`. When more rows exist, the last line is `{"@pagination": {"has_more": true, "row_count": N, "hint": "..."}}`.
- List output (`schema tables|indexes|constraints`, `connection list`, `credential list`, `config list-keys`): one JSON record per line, no wrapper key. `--format json`/`yaml` wraps the records in a `{"data": [...]}` envelope.
- Single resources and receipts (`schema describe|search|dump`, `query count|explain`, write receipts, connection/credential/config receipts): one compact JSON line by default; pretty JSON with `--format json`, YAML with `--format yaml`. Write receipts look like `{"result": "ok", "rows_affected": 5, "command": "UPDATE"}`.
- CSV applies to query commands only; elsewhere `--format csv` is rejected with `unknown format "csv", expected: json, yaml, jsonl`. Only `query.format` may persist csv; within query commands, non-tabular output (count, explain, write receipts) falls back to jsonl when csv is in effect
- Errors always go to stderr as JSON `{ "error": "...", "fixable_by": "agent"|"human"|"retry", "hint"?: "...", "retry_after_seconds"?: N }` with non-zero exit code
- Non-error advisories go to stderr as structured `{"notice": "...", "hint": "..."}` JSON lines
- `--color auto|always|never` (default auto) colorizes JSON/YAML/NDJSON when the stream is a terminal; piped output stays plain
- `--debug` (`-d`) logs `[debug] connection: <redacted>` and `[debug] query: <sql>` to stderr before execution — stdout stays clean NDJSON
- NULLs preserved in query results, empty fields pruned in admin output
- Long strings truncated with per-row `@truncated` metadata showing original lengths
- `--compact` mode emits typed NDJSON lines (column names once, rows as arrays) for reduced token count

```bash
agent-sql run "SELECT * FROM users"                        # JSONL output (default)
agent-sql --format json run "SELECT * FROM users"          # JSON envelope output
agent-sql --full run "SELECT * FROM users"                 # expand all fields
agent-sql --expand name,bio run "SELECT * FROM users"      # expand specific fields
agent-sql --format yaml run "SELECT * FROM users"          # YAML output
agent-sql --format csv run "SELECT * FROM users"           # CSV output (query commands only)
agent-sql config set defaults.format json                  # persistent format default
```

## Configuration

Persistent settings stored in `~/.config/agent-sql/config.json`:

| Key | Default | Description |
| --- | --- | --- |
| `defaults.format` | jsonl | Default output format, all commands (jsonl/json/yaml) |
| `query.format` | jsonl | Default format for query commands (jsonl/json/yaml/csv); overrides `defaults.format` there |
| `defaults.limit` | 20 | Default row limit for queries |
| `query.timeout` | 30000 | Query timeout in milliseconds |
| `query.maxRows` | 10000 | Maximum rows per query |
| `truncation.maxLength` | 200 | String truncation threshold |

```bash
agent-sql config set defaults.limit 50
agent-sql config get query.timeout                     # single key
agent-sql config get query.timeout defaults.limit      # multi-key: one NDJSON line per key
agent-sql config list-keys                             # all keys with defaults and ranges
agent-sql config reset                                 # reset all to defaults
```

## Connection resolution

Resolution order: `-c` flag > `AGENT_SQL_CONNECTION` env > config default. The `-c` flag accepts saved aliases, file paths (e.g. `./data.db`, `./data.duckdb`), and connection URLs (e.g. `postgres://user:pass@host/db`, `mariadb://user:pass@host/db`, `duckdb://`, `mssql://user:pass@host/db`, `sqlserver://user:pass@host/db`).

## Environment variables

| Variable | Description |
| --- | --- |
| `AGENT_SQL_CONNECTION` | Default connection alias |
| `AGENT_SQL_DUCKDB_PATH` | Path to `duckdb` CLI binary (default: found via `$PATH`) |
| `AGENT_SQL_SNOWFLAKE_TOKEN` | PAT for ad-hoc Snowflake connections |
| `XDG_CONFIG_HOME` | Override config directory (default: `~/.config`) |

## Development

```bash
make build                   # build binary
make dev ARGS="--help"       # run in dev mode
make test                    # run tests
make lint                    # lint
```

## License

PolyForm Perimeter License 1.0.0 — see [LICENSE](LICENSE).
