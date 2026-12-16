// Package resolve maps connection aliases, URLs, and file paths to
// concrete driver connections. Separated from the driver package to
// avoid import cycles.
//
// File layout:
//   - resolve.go: top-level Resolve dispatch (alias / ad-hoc / config).
//   - policy.go: write permission, credential validation helpers.
//   - urlparse.go: ad-hoc host:port URL reading.
//   - connectors.go: the per-driver dispatch table.
//   - connect_pg.go / connect_mysql.go / connect_snowflake.go /
//     connect_mssql.go / connect_file.go: per-driver Connect wiring.
//
// Adding a new driver: add an entry to driver.Registry, a
// connect_<driver>.go here, and its row in connectors.
package resolve

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
)

// Opts configures driver resolution.
type Opts struct {
	Connection string
	Write      bool
}

// Resolve resolves a connection alias, URL, or file path to a driver.Connection.
func Resolve(ctx context.Context, opts Opts) (driver.Connection, error) {
	target := resolveAlias(opts.Connection)
	switch {
	case target == "":
		return nil, errors.New(
			fmt.Sprintf("No connection specified and no default configured. Available connections: %s. %s", listAliases(), errors.ConnTip),
			errors.FixableByAgent,
		)
	case driver.IsConnectionURL(target):
		return connectAdHocURL(ctx, target, opts.Write)
	case driver.IsFilePath(target):
		return connectAdHocFile(ctx, target, opts.Write)
	}
	return resolveFromConfig(ctx, target, opts.Write)
}

func resolveAlias(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if env := strings.TrimSpace(os.Getenv("AGENT_SQL_CONNECTION")); env != "" {
		return env
	}
	return config.GetDefaultAlias()
}

// connectAdHocURL opens a URL given on the command line. Always read-only:
// write needs a stored connection whose credential grants it.
func connectAdHocURL(ctx context.Context, connStr string, write bool) (driver.Connection, error) {
	if write {
		return nil, rejectAdHocWrite()
	}
	d := driver.DetectDriverFromURL(connStr)
	c, ok := connectors[d]
	if !ok {
		return nil, errors.New(fmt.Sprintf("Unsupported driver: %s", d), errors.FixableByAgent)
	}
	return c.adHoc(ctx, d, connStr)
}

// connectAdHocFile opens a database file given by path. SQLite is the one
// ad-hoc target that may be written: the file is the user's own.
func connectAdHocFile(ctx context.Context, path string, write bool) (driver.Connection, error) {
	switch driver.DetectDriverFromURL(path) {
	case driver.DriverSQLite:
		return connectSqliteAdHoc(ctx, path, write)
	case driver.DriverDuckDB:
		if write {
			return nil, rejectAdHocWrite()
		}
		return connectDuckDbAdHoc(ctx, path)
	}
	return nil, errors.New(
		fmt.Sprintf("Cannot infer driver for file path %q. Recognized extensions: .db, .sqlite, .sqlite3, .db3 (sqlite); .duckdb (duckdb). Use a connection URL or --driver to disambiguate.", path),
		errors.FixableByAgent,
	)
}

func resolveFromConfig(ctx context.Context, alias string, write bool) (driver.Connection, error) {
	stored := config.GetConnection(alias)
	if stored == nil {
		return nil, errors.NotFound(alias, configAliases())
	}
	conn := *stored

	d := driver.Driver(conn.Driver)
	if d == "" && conn.URL != "" {
		d = driver.DetectDriverFromURL(conn.URL)
	}
	if d == "" {
		return nil, errors.New("Cannot determine driver type.", errors.FixableByAgent)
	}
	c, ok := connectors[d]
	if !ok {
		return nil, errors.New(fmt.Sprintf("Unknown driver '%s'.", d), errors.FixableByAgent)
	}
	// The connect functions read the driver's defaults off the connection.
	conn.Driver = string(d)

	cred, err := credFor(&conn)
	if err != nil {
		return nil, err
	}
	if write {
		if err := checkWritePermission(d, cred, alias); err != nil {
			return nil, err
		}
	}
	creds, err := authFor(d, &conn, cred)
	if err != nil {
		return nil, err
	}

	return c.stored(ctx, &conn, creds, !write)
}

// listAliases returns the saved connection aliases as a comma-separated
// string for error messages, or "(none configured)" if empty.
func listAliases() string {
	a := configAliases()
	if len(a) == 0 {
		return "(none configured)"
	}
	return strings.Join(a, ", ")
}

func configAliases() []string {
	conns := config.GetConnections()
	out := make([]string, 0, len(conns))
	for k := range conns {
		out = append(out, k)
	}
	return out
}

// resolveFilePath returns the file path for a SQLite or DuckDB stored
// connection, preferring the Path field but falling back to URL with
// the scheme stripped (urlPrefix is "sqlite://" or "duckdb://").
func resolveFilePath(conn *config.Connection, urlPrefix string) string {
	if conn.Path != "" {
		return conn.Path
	}
	if conn.URL != "" {
		return strings.TrimPrefix(conn.URL, urlPrefix)
	}
	return ""
}
