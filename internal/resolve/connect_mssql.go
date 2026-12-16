package resolve

import (
	"cmp"
	"context"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/driver/mssql"
)

// connectMssqlURL connects from an ad-hoc sqlserver:// or mssql:// URL.
func connectMssqlURL(_ context.Context, d driver.Driver, connStr string) (driver.Connection, error) {
	u, err := parseAdHocURL(connStr)
	if err != nil {
		return nil, err
	}
	return mssql.Connect(mssql.Opts{
		Host: u.Host, Port: parsePort(u.Port, driver.Lookup(d).DefaultPort), Database: u.Database,
		Username: u.Username, Password: u.Password, Readonly: true,
		Options: u.Options,
	})
}

// connectMssqlStored connects to a stored mssql connection.
func connectMssqlStored(_ context.Context, conn *config.Connection, creds auth, readonly bool) (driver.Connection, error) {
	host, port, database := conn.Target()
	return mssql.Connect(mssql.Opts{
		Host: cmp.Or(host, "localhost"), Port: port,
		Database: database, Username: creds.Username, Password: creds.Secret,
		Readonly: readonly,
		Options:  conn.Options,
	})
}
