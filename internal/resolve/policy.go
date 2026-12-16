package resolve

import (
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
// password for user/password drivers and the token for token drivers.
type auth struct {
	Username string
	Secret   string
}

// authFor turns a credential into what the driver's kind of authentication
// needs, or says what is missing. It is the one place that knows which shapes
// of credential a driver accepts.
func authFor(d driver.Driver, cred *credential.Credential) (auth, error) {
	info := driver.Lookup(d)
	switch info.Credential {
	case driver.CredentialUserPass:
		if cred == nil || cred.Username == "" || cred.Password == "" {
			return auth{}, errors.New(info.DisplayLabel+" requires a credential.", errors.FixableByHuman)
		}
		return auth{Username: cred.Username, Secret: cred.Password}, nil
	case driver.CredentialToken:
		if cred == nil || cred.Password == "" {
			return auth{}, errors.New(info.DisplayLabel+" requires a PAT credential.", errors.FixableByHuman)
		}
		return auth{Secret: cred.Password}, nil
	}
	return auth{}, nil
}
