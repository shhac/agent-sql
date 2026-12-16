package credential

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/shhac/lib-agent-cli/creds"
	oauthclient "github.com/shhac/lib-agent-oauth-client"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver/snowflake"
	"github.com/shhac/agent-sql/internal/errors"
)

// A snowflake-oauth credential logs a person in to one Snowflake account
// through Snowflake's built-in OAuth client for local applications
// (SNOWFLAKE$LOCAL_APPLICATION): a public client, PKCE, a redirect to
// 127.0.0.1. Nothing is registered in Snowflake or in the company's identity
// provider; single sign-on happens on Snowflake's own login page.
//
// What is kept is the session, never a password: an access token good for ten
// minutes and a refresh token, in the OS keychain only. A host with no usable
// keychain cannot log in; writing a refresh token to a file is not offered.

const (
	// snowflakeClientID is the client every local application presents. Sent
	// in the request body with no secret, which is what makes it a public
	// client to Snowflake.
	snowflakeClientID = "LOCAL_APPLICATION"

	// Without this scope Snowflake issues no refresh token, and the login
	// would last ten minutes.
	scopeRefreshToken = "refresh_token"

	// loginTimeout is how long `credential login` waits for the person to get
	// through their identity provider, second factor included.
	loginTimeout = 5 * time.Minute
)

// sessionService is a keychain service of its own, so a session can never be
// read as a credential's secret or collide with one: both are keyed by the
// credential's name.
const sessionService = keychainService + ".session"

// The env prefix is the CLI's own, so AGENT_SQL_NO_KEYCHAIN turns this store
// off together with the credential one.
var sessionKeychain oauthclient.SecretStore = creds.NewKeychainWithEnvPrefix(sessionService, "AGENT_SQL")

// snowflakeProvider is the OAuth provider an account is. Snowflake publishes
// no discovery document, so the endpoints are written out. The issuer is what
// Snowflake names itself in the login redirect's iss parameter (the account's
// origin plus /oauth, seen on a live account); the redirect is refused unless
// it matches, and it is what ties a stored session to its account.
var snowflakeProvider = func(account string) (oauthclient.Provider, error) {
	origin, err := snowflake.Origin(account)
	if err != nil {
		return oauthclient.Provider{}, err
	}
	return oauthclient.Provider{
		Issuer:                origin + "/oauth",
		AuthorizationEndpoint: origin + "/oauth/authorize",
		TokenEndpoint:         origin + "/oauth/token-request",
	}, nil
}

func snowflakeScopes(role string) []string {
	if role == "" {
		return []string{scopeRefreshToken}
	}
	return []string{scopeRefreshToken, "session:role:" + role}
}

func sessionSource(name string) oauthclient.TokenSource {
	return oauthclient.TokenSource{
		Client:   oauthHTTP,
		Store:    oauthclient.KeyringStore{Keyring: sessionKeychain, Account: name},
		LockPath: filepath.Join(config.ConfigDir(), "sessions", url.PathEscape(name)+".lock"),
	}
}

// LoginPrompt is told where the person's browser has to go, in case it could
// not be opened for them.
type LoginPrompt func(authorizeURL string)

// Login runs the browser login for a snowflake-oauth credential and keeps the
// session. It blocks until the person finishes, gives up, or loginTimeout
// passes.
func Login(ctx context.Context, name string, prompt LoginPrompt) (expiresAt time.Time, err error) {
	cred, err := loginCredential(name)
	if err != nil {
		return time.Time{}, err
	}
	provider, err := snowflakeProvider(cred.Account)
	if err != nil {
		return time.Time{}, err
	}
	source := sessionSource(name)
	// Checked before the browser opens: a login that succeeds and then has
	// nowhere to be kept wastes the person's second factor.
	if _, err := source.Store.Load(); err != nil && !stderrors.Is(err, oauthclient.ErrNoSession) &&
		!stderrors.Is(err, oauthclient.ErrCorruptSession) {
		return time.Time{}, sessionStoreError(name, err)
	}

	callback, err := oauthclient.Listen(loopback)
	if err != nil {
		return time.Time{}, errors.Wrap(err, errors.FixableByRetry)
	}
	defer callback.Close()
	request, err := provider.NewAuthCodeRequest(snowflakeClientID, callback.RedirectURI(), snowflakeScopes(cred.Role))
	if err != nil {
		return time.Time{}, err
	}
	authorizeURL, err := provider.AuthorizeURL(request)
	if err != nil {
		return time.Time{}, err
	}
	prompt(authorizeURL)
	_ = openBrowser(authorizeURL)

	code, err := callback.Wait(ctx, request, loginTimeout)
	if err != nil {
		return time.Time{}, loginFailed(name, err)
	}
	token, err := oauthHTTP.ExchangeCode(ctx, provider, request, code)
	if err != nil {
		return time.Time{}, loginFailed(name, err)
	}
	if token.RefreshToken == "" {
		return time.Time{}, errors.New(
			fmt.Sprintf("Snowflake logged %q in but issued no refresh token, so the login would end in minutes.", name),
			errors.FixableByHuman,
		).WithHint("The account's OAuth policy may not allow refresh tokens for local applications. Ask a Snowflake admin.")
	}
	if err := source.Save(ctx, provider.NewSession(snowflakeClientID, token)); err != nil {
		return time.Time{}, sessionStoreError(name, err)
	}
	return token.ExpiresAt, nil
}

// loopback is where the browser is sent back to. Snowflake's built-in client
// accepts http://127.0.0.1 on any port and nothing else: a path, or
// "localhost", is refused as a redirect URI mismatch (checked against a live
// account; its documentation suggests a path is allowed).
var loopback = oauthclient.LoopbackConfig{Host: "127.0.0.1", Path: "/", AppName: "agent-sql"}

var (
	openBrowser = oauthclient.OpenBrowser
	oauthHTTP   = &oauthclient.Client{}
)

// Logout forgets a credential's session. Logging out when not logged in is
// not an error.
func Logout(ctx context.Context, name string) error {
	if _, err := loginCredential(name); err != nil {
		return err
	}
	return forgetSession(ctx, name)
}

// AccessToken returns the function a driver calls for a current access token
// for account. It never prompts: with no session, or one that can no longer be
// renewed, the error says to log in.
//
// The session must have been issued by this account. A credential re-pointed
// at another account does not carry its old login there.
func AccessToken(name string, cred Credential, account string) (func(context.Context) (string, error), error) {
	if !strings.EqualFold(cred.Account, account) {
		return nil, errors.New(
			fmt.Sprintf("Credential %q logs in to Snowflake account %q, not %q.", name, cred.Account, account),
			errors.FixableByHuman,
		).WithHint("Use a snowflake-oauth credential added with this connection's --account.")
	}
	provider, err := snowflakeProvider(cred.Account)
	if err != nil {
		return nil, err
	}
	source := sessionSource(name)
	return func(ctx context.Context) (string, error) {
		session, err := source.Session(ctx)
		if err != nil {
			return "", sessionError(name, err)
		}
		if session.Issuer != provider.Issuer || session.TokenEndpoint != provider.TokenEndpoint {
			return "", notLoggedIn(name, "its login was for a different account")
		}
		return session.AccessToken, nil
	}, nil
}

// SessionState describes a credential's login for `credential list`.
type SessionState struct {
	// Status is "logged in", "logged out" or "unavailable".
	Status string
	// AccessTokenExpires is when the current access token lapses. The session
	// outlives it for as long as the refresh token is accepted, which only
	// Snowflake knows.
	AccessTokenExpires time.Time
}

// DescribeSession reports whether a login credential has a session, without
// refreshing it or touching the network.
func DescribeSession(name string) SessionState {
	session, err := sessionSource(name).Store.Load()
	switch {
	case stderrors.Is(err, oauthclient.ErrNoSession), stderrors.Is(err, oauthclient.ErrCorruptSession):
		return SessionState{Status: "logged out"}
	case err != nil:
		return SessionState{Status: "unavailable"}
	}
	return SessionState{Status: "logged in", AccessTokenExpires: session.ExpiresAt}
}

// forgetSession deletes whatever session is stored under a credential's name.
// A host with no keychain has no session to forget.
func forgetSession(ctx context.Context, name string) error {
	err := deleteSession(ctx, name)
	if err == nil || stderrors.Is(err, creds.ErrKeychainUnavailable) {
		return nil
	}
	return err
}

// deleteSession removes a session under the refresh lock, so a refresh that
// is finishing in another process cannot put it back. The lock is not taken
// when there is nothing stored: some keychains report deleting an absent item
// as a failure.
func deleteSession(ctx context.Context, name string) error {
	source := sessionSource(name)
	return source.Locked(ctx, func() error {
		_, err := source.Store.Load()
		switch {
		case stderrors.Is(err, oauthclient.ErrNoSession):
			return nil
		case stderrors.Is(err, creds.ErrKeychainUnavailable):
			return err
		case err != nil && !stderrors.Is(err, oauthclient.ErrCorruptSession):
			return sessionStoreError(name, err)
		}
		if err := source.Store.Delete(); err != nil {
			return sessionStoreError(name, err)
		}
		return nil
	})
}

func loginCredential(name string) (*Credential, error) {
	cred, err := Get(name)
	if err != nil {
		return nil, err
	}
	if cred == nil {
		return nil, &NotFoundError{Name: name}
	}
	if !cred.LogsIn() {
		return nil, errors.New(
			fmt.Sprintf("Credential %q holds a stored secret; there is nothing to log in to.", name),
			errors.FixableByAgent,
		).WithHint("Only credentials added with --kind snowflake-oauth log in.")
	}
	return cred, nil
}

func sessionError(name string, err error) error {
	switch {
	case stderrors.Is(err, oauthclient.ErrNoSession):
		return notLoggedIn(name, "nobody has logged in")
	case stderrors.Is(err, oauthclient.ErrSessionExpired):
		return notLoggedIn(name, "its login has expired")
	case stderrors.Is(err, oauthclient.ErrCorruptSession):
		return notLoggedIn(name, "its stored login cannot be read")
	case stderrors.Is(err, oauthclient.ErrStoreLocked), stderrors.Is(err, creds.ErrKeychainUnavailable):
		return sessionStoreError(name, err)
	}
	// What is left is a failure to reach Snowflake or to understand it, which
	// a new login would not fix.
	return errors.New(
		fmt.Sprintf("Could not refresh the Snowflake login for credential %q: %v", name, err),
		errors.FixableByRetry,
	)
}

func notLoggedIn(name, why string) *errors.QueryError {
	return errors.New(
		fmt.Sprintf("Credential %q is not logged in to Snowflake: %s.", name, why),
		errors.FixableByHuman,
	).WithHint(fmt.Sprintf("A person must run: agent-sql credential login %s", name))
}

func sessionStoreError(name string, err error) *errors.QueryError {
	if stderrors.Is(err, oauthclient.ErrStoreLocked) {
		return lockedError(name, "used")
	}
	if stderrors.Is(err, creds.ErrKeychainUnavailable) {
		return errors.New(
			fmt.Sprintf("Credential %q needs the OS keychain to keep its login, and none is available here.", name),
			errors.FixableByHuman,
		).WithHint("A Snowflake login is never written to a file. Use a PAT credential on this host instead.")
	}
	return errors.New(
		fmt.Sprintf("The login for credential %q could not be kept: %v", name, err),
		errors.FixableByHuman,
	)
}

func loginFailed(name string, err error) *errors.QueryError {
	if stderrors.Is(err, oauthclient.ErrDenied) {
		return errors.New(fmt.Sprintf("The Snowflake login for %q was declined.", name), errors.FixableByHuman)
	}
	return errors.New(
		fmt.Sprintf("The Snowflake login for %q did not complete: %v", name, err),
		errors.FixableByHuman,
	).WithHint(fmt.Sprintf("Run it again: agent-sql credential login %s", name))
}
