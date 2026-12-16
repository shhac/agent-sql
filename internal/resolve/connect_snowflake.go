package resolve

import (
	"context"
	"os"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/driver/snowflake"
	"github.com/shhac/agent-sql/internal/errors"
)

// connectSnowflakeURL connects from an ad-hoc snowflake:// URL. The PAT
// token comes from AGENT_SQL_SNOWFLAKE_TOKEN -- ad-hoc URLs cannot
// embed the token because Snowflake URLs don't have a userinfo slot
// in our grammar.
func connectSnowflakeURL(_ context.Context, _ driver.Driver, connStr string) (driver.Connection, error) {
	token := os.Getenv("AGENT_SQL_SNOWFLAKE_TOKEN")
	if token == "" {
		return nil, errors.New("Ad-hoc Snowflake connections require AGENT_SQL_SNOWFLAKE_TOKEN.", errors.FixableByHuman)
	}
	parsed, err := snowflake.ParseURL(connStr)
	if err != nil {
		return nil, err
	}
	return snowflake.Connect(snowflake.Opts{
		Account: parsed.Account, Database: parsed.Database, Schema: parsed.Schema,
		Warehouse: parsed.Warehouse, Role: parsed.Role,
		Auth: snowflake.PAT(token), Readonly: true,
		Options: parsed.Options,
	})
}

// connectSnowflakeStored connects to a stored snowflake connection, signing
// requests with the credential's PAT or with the access token of its login.
func connectSnowflakeStored(_ context.Context, conn *config.Connection, creds auth, readonly bool) (driver.Connection, error) {
	return snowflake.Connect(snowflake.Opts{
		Account: conn.Account, Database: conn.Database, Schema: conn.Schema,
		Warehouse: conn.Warehouse, Role: conn.Role,
		Auth: snowflakeSigning(creds), Readonly: readonly,
		Options: conn.Options,
	})
}

func snowflakeSigning(creds auth) snowflake.Auth {
	if creds.Token != nil {
		return snowflake.Auth{Token: creds.Token, Type: snowflake.TokenTypeOAuth}
	}
	return snowflake.PAT(creds.Secret)
}
