package resolve

import (
	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/driver/mssql"
)

// connectMssqlURL connects from an ad-hoc sqlserver:// or mssql:// URL.
func connectMssqlURL(connStr string) (driver.Connection, error) {
	u, err := parseGenericURL(connStr)
	if err != nil {
		return nil, err
	}
	return mssql.Connect(mssql.Opts{
		Host: u.Host, Port: parsePort(u.Port, driver.Lookup(driver.DriverMSSQL).DefaultPort), Database: u.Database,
		Username: u.Username, Password: u.Password, Readonly: true,
		Options: u.Options,
	})
}

// connectMssqlConfig connects to a stored mssql connection.
func connectMssqlConfig(conn *config.Connection, creds auth, readonly bool) (driver.Connection, error) {
	info := driver.Lookup(driver.DriverMSSQL)
	return mssql.Connect(mssql.Opts{
		Host: orStr(conn.Host, "localhost"), Port: orInt(conn.Port, info.DefaultPort),
		Database: conn.Database, Username: creds.Username, Password: creds.Secret,
		Readonly: readonly,
		Options:  conn.Options,
	})
}
