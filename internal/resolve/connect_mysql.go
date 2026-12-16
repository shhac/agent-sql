package resolve

import (
	"cmp"
	"context"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/driver/mysql"
)

// MySQL and MariaDB share the driver; the driver's name is the variant it is
// told to behave as (MariaDB spells its statement timeout differently).

// connectMysqlURL connects from an ad-hoc mysql:// or mariadb:// URL.
func connectMysqlURL(_ context.Context, d driver.Driver, connStr string) (driver.Connection, error) {
	u, err := parseAdHocURL(connStr)
	if err != nil {
		return nil, err
	}
	return mysql.Connect(mysql.Opts{
		Host: u.Host, Port: parsePort(u.Port, driver.Lookup(d).DefaultPort), Database: u.Database,
		Username: u.Username, Password: u.Password, Readonly: true, Variant: string(d),
		Options: u.Options,
	})
}

// connectMysqlStored connects to a stored mysql or mariadb connection.
func connectMysqlStored(_ context.Context, conn *config.Connection, creds auth, readonly bool) (driver.Connection, error) {
	host, port, database := conn.Target()
	return mysql.Connect(mysql.Opts{
		Host: cmp.Or(host, "localhost"), Port: port,
		Database: cmp.Or(database, driver.Lookup(driver.Driver(conn.Driver)).DefaultDB),
		Username: creds.Username, Password: creds.Secret,
		Readonly: readonly, Variant: conn.Driver,
		Options: conn.Options,
	})
}
