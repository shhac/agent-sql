package resolve

import (
	"context"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
)

// connector is how one driver is reached: from a URL on the command line, and
// from a stored connection. Every driver in driver.AllDrivers has a row, which
// a test holds it to; a driver added without one would otherwise compile and
// fail only when someone used it.
type connector struct {
	adHoc  func(ctx context.Context, d driver.Driver, connStr string) (driver.Connection, error)
	stored func(ctx context.Context, conn *config.Connection, creds auth, readonly bool) (driver.Connection, error)
}

var connectors = map[driver.Driver]connector{
	driver.DriverPG:          {adHoc: connectPgURL, stored: connectPgStored},
	driver.DriverCockroachDB: {adHoc: connectPgURL, stored: connectPgStored},
	driver.DriverMySQL:       {adHoc: connectMysqlURL, stored: connectMysqlStored},
	driver.DriverMariaDB:     {adHoc: connectMysqlURL, stored: connectMysqlStored},
	driver.DriverMSSQL:       {adHoc: connectMssqlURL, stored: connectMssqlStored},
	driver.DriverSnowflake:   {adHoc: connectSnowflakeURL, stored: connectSnowflakeStored},
	driver.DriverSQLite:      {adHoc: connectSqliteURL, stored: connectSqliteStored},
	driver.DriverDuckDB:      {adHoc: connectDuckDbURL, stored: connectDuckDbStored},
}
