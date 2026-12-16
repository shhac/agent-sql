package resolve

import (
	"cmp"
	"context"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/driver/pg"
)

// connectPgURL connects from an ad-hoc postgres:// or cockroachdb:// URL. The
// URL goes to pgx whole, which reads far more of it than host and port
// (multiple hosts, passfile, service files).
func connectPgURL(ctx context.Context, _ driver.Driver, connStr string) (driver.Connection, error) {
	return pg.ConnectURL(ctx, connStr, true)
}

// connectPgStored connects to a stored pg or cockroachdb connection. Both
// speak the PostgreSQL wire protocol; only their defaults differ.
func connectPgStored(ctx context.Context, conn *config.Connection, creds auth, readonly bool) (driver.Connection, error) {
	host, port, database := conn.Target()
	return pg.Connect(ctx, pg.Opts{
		Host: cmp.Or(host, "localhost"), Port: port,
		Database: cmp.Or(database, driver.Lookup(driver.Driver(conn.Driver)).DefaultDB),
		Username: creds.Username, Password: creds.Secret, Readonly: readonly,
		Options: conn.Options,
	})
}
