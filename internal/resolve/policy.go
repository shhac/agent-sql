package resolve

import (
	"context"
	"fmt"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/credential"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
)

// rejectAdHocWrite returns the canonical "ad-hoc connections cannot be
// used in write mode" error. Stored connections are the only path that
// can opt into writes, gated by an explicit credential WritePermission.
func rejectAdHocWrite() *errors.QueryError {
	return errors.New("Write mode is not available for ad-hoc connections.", errors.FixableByHuman)
}

// credFor resolves the credential a stored connection references, or nil if
// it references none. A credential that is stored but cannot be read is an
// error here, before any driver sees it.
func credFor(conn *config.Connection) (*credential.Credential, error) {
	if conn.Credential == "" {
		return nil, nil
	}
	return credential.Get(conn.Credential)
}

// checkWritePermission gates write-mode access. The credential must
// exist (for drivers that authenticate) and have WritePermission set.
func checkWritePermission(d driver.Driver, cred *credential.Credential, alias string) error {
	if cred != nil && !cred.WritePermission {
		return errors.New(
			fmt.Sprintf("Write mode requested but credential for connection '%s' has writePermission disabled.", alias),
			errors.FixableByHuman,
		)
	}

	info := driver.Lookup(d)
	if info.Credential != driver.CredentialNone && cred == nil {
		return errors.New(
			fmt.Sprintf("Write mode requested but %s connection '%s' has no credential.", info.DisplayLabel, alias),
			errors.FixableByHuman,
		)
	}
	return nil
}

// auth is what a stored connection authenticates with. Secret is the
// password for user/password drivers and the token for token drivers. Token
// is set instead of Secret when the credential is a login: the driver asks it
// for a current access token on every request.
type auth struct {
	Username string
	Secret   string
	Token    func(ctx context.Context) (string, error)
}

// authFor turns a credential into what the driver's kind of authentication
// needs, or says what is missing. It is the one place that knows which shapes
// of credential a driver accepts.
func authFor(d driver.Driver, conn *config.Connection, cred *credential.Credential) (auth, error) {
	info := driver.Lookup(d)
	if cred != nil && cred.LogsIn() {
		return loginAuth(d, conn, cred)
	}
	switch info.Credential {
	case driver.CredentialUserPass:
		if cred == nil || cred.Username == "" || cred.Password == "" {
			return auth{}, errors.New(info.DisplayLabel+" requires a credential.", errors.FixableByHuman)
		}
		return auth{Username: cred.Username, Secret: cred.Password}, nil
	case driver.CredentialToken:
		if cred == nil || cred.Password == "" {
			return auth{}, errors.New(info.DisplayLabel+" requires a PAT or snowflake-oauth credential.", errors.FixableByHuman)
		}
		return auth{Secret: cred.Password}, nil
	}
	return auth{}, nil
}

// loginAuth is for a credential that logs a person in.
func loginAuth(d driver.Driver, conn *config.Connection, cred *credential.Credential) (auth, error) {
	if err := checkLoginPairing(d, conn, cred); err != nil {
		return auth{}, err
	}
	token, err := credential.AccessToken(conn.Credential, *cred, conn.Account)
	if err != nil {
		return auth{}, err
	}
	return auth{Token: token}, nil
}

// checkLoginPairing: a login belongs to one driver, and its tokens go only to
// the account it was added for.
func checkLoginPairing(d driver.Driver, conn *config.Connection, cred *credential.Credential) error {
	if d != driver.DriverSnowflake {
		return errors.New(
			fmt.Sprintf("Credential %q is a Snowflake login and cannot authenticate a %s connection.",
				conn.Credential, driver.Lookup(d).DisplayLabel),
			errors.FixableByHuman,
		)
	}
	return cred.BoundTo(conn.Credential, conn.Account)
}

// CheckCredential reports whether a stored connection's credential can be
// used with it at all, so that `connection add` and `connection update`
// refuse a pairing that every later query would refuse. It only covers what
// is decided by the pairing itself; a missing secret or an ended login is
// reported when connecting.
func CheckCredential(conn *config.Connection) error {
	summary, found := credential.Describe(conn.Credential)
	if !found || !summary.LogsIn() {
		return nil
	}
	cred, err := credential.Get(conn.Credential)
	if err != nil || cred == nil {
		return err
	}
	return checkLoginPairing(storedDriver(conn), conn, cred)
}

// storedDriver is the driver a stored connection names, or the one its URL
// implies when it names none.
func storedDriver(conn *config.Connection) driver.Driver {
	if conn.Driver == "" && conn.URL != "" {
		return driver.DetectDriverFromURL(conn.URL)
	}
	return driver.Driver(conn.Driver)
}
