package snowflake

import (
	"context"
	"fmt"
	"regexp"

	"github.com/shhac/agent-sql/internal/errors"
)

// The values of X-Snowflake-Authorization-Token-Type this driver sends.
const (
	TokenTypePAT   = "PROGRAMMATIC_ACCESS_TOKEN"
	TokenTypeOAuth = "OAUTH"
)

// Auth is what each request to the SQL API is signed with. Token is asked
// for every request, the polls of a long statement included, because an
// OAuth access token lives ten minutes and a statement can outlast it.
type Auth struct {
	Token func(ctx context.Context) (string, error)
	Type  string
}

// PAT is the Auth for a programmatic access token. An empty one is no Auth at
// all, which Connect refuses.
func PAT(token string) Auth {
	if token == "" {
		return Auth{}
	}
	return Auth{Token: func(context.Context) (string, error) { return token, nil }, Type: TokenTypePAT}
}

var accountPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Origin is the https origin of an account's API and login endpoints.
//
// The account is pasted into a hostname, and that host is sent a bearer token
// on every request. Anything but hostname characters is refused: "evil.example/"
// would otherwise make the host evil.example with the Snowflake domain as a
// path.
func Origin(account string) (string, error) {
	if !accountPattern.MatchString(account) {
		return "", errors.New(
			fmt.Sprintf("Snowflake account %q is not an account identifier.", account),
			errors.FixableByHuman,
		).WithHint("Use the account identifier alone, e.g. myorg-myaccount (letters, digits, '-', '_' and '.').")
	}
	return "https://" + account + ".snowflakecomputing.com", nil
}
