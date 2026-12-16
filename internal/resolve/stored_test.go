package resolve

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/credential"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
	"github.com/shhac/agent-sql/internal/testutil"
)

func sqliteFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("CREATE TABLE t (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	return path
}

func storeConnection(t *testing.T, alias string, conn config.Connection) {
	t.Helper()
	if err := config.StoreConnection(alias, conn); err != nil {
		t.Fatalf("StoreConnection: %v", err)
	}
}

func storeCredential(t *testing.T, name string, cred credential.Credential) {
	t.Helper()
	if _, err := credential.Store(name, cred); err != nil {
		t.Fatalf("credential.Store: %v", err)
	}
}

func insert(t *testing.T, conn driver.Connection) error {
	t.Helper()
	_, err := conn.Query(context.Background(), "INSERT INTO t (n) VALUES (1)", driver.QueryOpts{Write: true})
	return err
}

// The write gate end to end: a stored connection opens read-only unless write
// is asked for, and write is granted only by a credential that allows it.
func TestStoredConnectionWriteGate(t *testing.T) {
	tests := []struct {
		name        string
		cred        *credential.Credential
		write       bool
		wantResolve bool
		wantInsert  bool
	}{
		{"read-only by default", nil, false, true, false},
		{"write without a credential is allowed for a file database", nil, true, true, true},
		{"write refused by the credential", &credential.Credential{Username: "u", Password: "p"}, true, false, false},
		{"write granted by the credential", &credential.Credential{Username: "u", Password: "p", WritePermission: true}, true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.IsolateConfig(t)
			conn := config.Connection{Driver: "sqlite", Path: sqliteFixture(t)}
			if tt.cred != nil {
				storeCredential(t, "c", *tt.cred)
				conn.Credential = "c"
			}
			storeConnection(t, "local", conn)

			drv, err := Resolve(context.Background(), Opts{Connection: "local", Write: tt.write})
			if resolved := err == nil; resolved != tt.wantResolve {
				t.Fatalf("Resolve err = %v, want resolved = %v", err, tt.wantResolve)
			}
			if err != nil {
				return
			}
			defer func() { _ = drv.Close() }()
			if inserted := insert(t, drv) == nil; inserted != tt.wantInsert {
				t.Errorf("INSERT succeeded = %v, want %v", inserted, tt.wantInsert)
			}
		})
	}
}

func TestStoredConnectionRequiresItsDriversCredential(t *testing.T) {
	tests := []struct {
		name     string
		conn     config.Connection
		cred     *credential.Credential
		wantText string
	}{
		{"pg with no credential", config.Connection{Driver: "pg", Host: "h"}, nil, "PostgreSQL requires a credential."},
		{"pg with no password", config.Connection{Driver: "pg", Host: "h"}, &credential.Credential{Username: "u"}, "PostgreSQL requires a credential."},
		{"mssql with no username", config.Connection{Driver: "mssql", Host: "h"}, &credential.Credential{Password: "p"}, "MSSQL requires a credential."},
		{"snowflake with no token", config.Connection{Driver: "snowflake", Account: "a"}, &credential.Credential{Username: "u"}, "Snowflake requires a PAT or snowflake-oauth credential."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.IsolateConfig(t)
			if tt.cred != nil {
				storeCredential(t, "c", *tt.cred)
				tt.conn.Credential = "c"
			}
			storeConnection(t, "db", tt.conn)

			_, err := Resolve(context.Background(), Opts{Connection: "db"})
			var qerr *errors.QueryError
			if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByHuman {
				t.Fatalf("err = %v, want a human-fixable error", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("err = %q, want %q", err, tt.wantText)
			}
		})
	}
}

func TestStoredConnectionLookup(t *testing.T) {
	t.Run("the environment picks the alias and the flag beats it", func(t *testing.T) {
		testutil.IsolateConfig(t)
		storeConnection(t, "from-env", config.Connection{Driver: "sqlite", Path: sqliteFixture(t)})
		t.Setenv("AGENT_SQL_CONNECTION", "from-env")

		drv, err := Resolve(context.Background(), Opts{})
		if err != nil {
			t.Fatalf("Resolve from env: %v", err)
		}
		_ = drv.Close()

		_, err = Resolve(context.Background(), Opts{Connection: "from-flag"})
		if err == nil || !strings.Contains(err.Error(), "from-flag") {
			t.Fatalf("err = %v, want the flag's alias reported missing", err)
		}
	})
	t.Run("an unknown alias lists the ones that exist", func(t *testing.T) {
		testutil.IsolateConfig(t)
		storeConnection(t, "local", config.Connection{Driver: "sqlite", Path: sqliteFixture(t)})
		_, err := Resolve(context.Background(), Opts{Connection: "nope"})
		if err == nil || !strings.Contains(err.Error(), "local") {
			t.Fatalf("err = %v, want the available aliases listed", err)
		}
	})
	t.Run("a connection with no driver and no URL", func(t *testing.T) {
		testutil.IsolateConfig(t)
		storeConnection(t, "blank", config.Connection{Host: "h"})
		_, err := Resolve(context.Background(), Opts{Connection: "blank"})
		var qerr *errors.QueryError
		if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByAgent {
			t.Fatalf("err = %v, want an agent-fixable error", err)
		}
	})
	t.Run("a credential reference that no longer exists", func(t *testing.T) {
		testutil.IsolateConfig(t)
		storeConnection(t, "db", config.Connection{Driver: "pg", Host: "h", Credential: "gone"})
		_, err := Resolve(context.Background(), Opts{Connection: "db"})
		if err == nil || err.Error() != "PostgreSQL requires a credential." {
			t.Fatalf("err = %v", err)
		}
	})
}

// A driver with no row here compiles and fails only when someone uses it.
func TestEveryDriverHasAConnectorAndARegistryEntry(t *testing.T) {
	for _, d := range driver.AllDrivers {
		c, ok := connectors[d]
		if !ok || c.adHoc == nil || c.stored == nil {
			t.Errorf("driver %q has no complete connector", d)
		}
		if _, ok := driver.Registry[d]; !ok {
			t.Errorf("driver %q has no registry entry", d)
		}
	}
	if len(connectors) != len(driver.AllDrivers) {
		t.Errorf("connectors has %d rows for %d drivers", len(connectors), len(driver.AllDrivers))
	}
}

// A credential that logs a person in to Snowflake is no use to another
// driver, and its tokens go only to the account it was added for.
func TestSnowflakeLoginCredentialIsHeldToItsDriverAndAccount(t *testing.T) {
	login := credential.Credential{Kind: credential.KindSnowflakeOAuth, Account: "myorg-acct"}
	tests := []struct {
		name     string
		conn     config.Connection
		wantText string
	}{
		{"another driver", config.Connection{Driver: "pg", Host: "h"}, "cannot authenticate a PostgreSQL connection"},
		{"another account", config.Connection{Driver: "snowflake", Account: "someone-else"}, `not "someone-else"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.IsolateConfig(t)
			storeCredential(t, "c", login)
			tt.conn.Credential = "c"
			storeConnection(t, "db", tt.conn)

			_, err := Resolve(context.Background(), Opts{Connection: "db"})
			var qerr *errors.QueryError
			if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByHuman {
				t.Fatalf("err = %v, want a human-fixable error", err)
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("err = %q, want it to mention %q", err, tt.wantText)
			}
		})
	}

	t.Run("writes need the credential's permission like any other", func(t *testing.T) {
		for _, permitted := range []bool{false, true} {
			testutil.IsolateConfig(t)
			writer := login
			writer.WritePermission = permitted
			storeCredential(t, "c", writer)
			storeConnection(t, "db", config.Connection{Driver: "snowflake", Account: "myorg-acct", Credential: "c"})

			_, err := Resolve(context.Background(), Opts{Connection: "db", Write: true})
			if permitted && err != nil {
				t.Errorf("permitted: %v", err)
			}
			if !permitted && (err == nil || !strings.Contains(err.Error(), "writePermission disabled")) {
				t.Errorf("not permitted: %v", err)
			}
		}
	})

	t.Run("its own account, not logged in", func(t *testing.T) {
		testutil.IsolateConfig(t)
		storeCredential(t, "c", login)
		storeConnection(t, "db", config.Connection{Driver: "snowflake", Account: "MYORG-ACCT", Credential: "c"})

		conn, err := Resolve(context.Background(), Opts{Connection: "db"})
		if err != nil {
			t.Fatalf("Resolve: %v (connecting makes no request, so a missing login surfaces on the first query)", err)
		}
		_, err = conn.Query(context.Background(), "SELECT 1", driver.QueryOpts{})
		var qerr *errors.QueryError
		if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByHuman {
			t.Fatalf("err = %v, want a human-fixable error", err)
		}
	})
}
