package credential

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	keyring "github.com/shhac/lib-agent-keyring"
	oauthclient "github.com/shhac/lib-agent-oauth-client"
	"github.com/shhac/lib-agent-oauth-client/oauthclienttest"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/errors"
)

const testAccount = "myorg-myaccount"

// snowflakeLogin stands the mock provider in for one Snowflake account, the
// test's own HTTP client in for the browser, and a fake in for the session
// keychain.
func snowflakeLogin(t *testing.T) (*oauthclienttest.IDP, *fakeKeychain) {
	t.Helper()
	useKeychain(t, &fakeKeychain{status: keyring.Ready})
	sessions := &fakeKeychain{status: keyring.Ready, items: map[string]string{}}
	idp := oauthclienttest.New(t)
	idp.OmitDiscovery = true

	swap(t, &sessionKeychain, oauthclient.SecretStore(sessions))
	swap(t, &oauthHTTP, &oauthclient.Client{HTTP: idp.Client()})
	swap(t, &snowflakeProvider, func(account string) (oauthclient.Provider, error) {
		if account != testAccount {
			return oauthclient.Provider{Issuer: "https://" + account + ".example", TokenEndpoint: "https://" + account + ".example/t"}, nil
		}
		return oauthclient.Provider{
			Issuer: idp.Issuer(), AuthorizationEndpoint: idp.AuthorizeEndpoint(), TokenEndpoint: idp.TokenEndpoint(),
		}, nil
	})
	swap(t, &openBrowser, func(authorizeURL string) error {
		go func() {
			resp, err := idp.Client().Get(authorizeURL)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	})
	return idp, sessions
}

// swap replaces one of the package's seams for the length of a test.
func swap[T any](t *testing.T, seam *T, with T) {
	t.Helper()
	original := *seam
	*seam = with
	t.Cleanup(func() { *seam = original })
}

func addLogin(t *testing.T, name string, cred Credential) {
	t.Helper()
	cred.Kind = KindSnowflakeOAuth
	if storage, err := Store(name, cred); err != nil || storage != StorageNone {
		t.Fatalf("Store = %q, %v", storage, err)
	}
}

func login(t *testing.T, name string) {
	t.Helper()
	if _, err := Login(context.Background(), name, func(string) {}); err != nil {
		t.Fatalf("Login: %v", err)
	}
}

func accessToken(t *testing.T, name string) (string, error) {
	t.Helper()
	cred, err := Get(name)
	if err != nil || cred == nil {
		t.Fatalf("Get = %v, %v", cred, err)
	}
	token, err := AccessToken(name, *cred, testAccount)
	if err != nil {
		return "", err
	}
	return token(context.Background())
}

func wantHuman(t *testing.T, err error, substr string) {
	t.Helper()
	wantFixableBy(t, err, errors.FixableByHuman, substr)
}

func wantFixableBy(t *testing.T, err error, by errors.FixableBy, substr string) {
	t.Helper()
	var qerr *errors.QueryError
	if !stderrors.As(err, &qerr) || qerr.FixableBy != by {
		t.Fatalf("err = %v, want an error fixable by %s", err, by)
	}
	if !strings.Contains(qerr.Error()+" "+qerr.Hint, substr) {
		t.Errorf("err = %q (hint %q), want it to mention %q", qerr, qerr.Hint, substr)
	}
}

func TestSnowflakeLoginKeepsASessionAndNoSecret(t *testing.T) {
	idp, sessions := snowflakeLogin(t)
	addLogin(t, "sf", Credential{Account: testAccount, Role: "ANALYST", WritePermission: true})

	var prompted string
	if _, err := Login(context.Background(), "sf", func(u string) { prompted = u }); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !strings.HasPrefix(prompted, idp.AuthorizeEndpoint()) {
		t.Errorf("prompted with %q", prompted)
	}
	query := idp.AuthorizeQuery
	if query.Get("client_id") != "LOCAL_APPLICATION" || query.Get("scope") != "refresh_token session:role:ANALYST" {
		t.Errorf("authorize request: client_id=%q scope=%q", query.Get("client_id"), query.Get("scope"))
	}
	redirect, err := url.Parse(query.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" ||
		strings.Trim(redirect.Path, "/") != "" {
		t.Errorf("redirect_uri = %q, want http://127.0.0.1:<port>/ and no path: Snowflake refuses anything else", query.Get("redirect_uri"))
	}

	var stored oauthclient.Session
	if err := json.Unmarshal([]byte(sessions.items["sf"]), &stored); err != nil {
		t.Fatalf("stored session: %v", err)
	}
	if stored.TokenEndpoint != idp.TokenEndpoint() || stored.Issuer != idp.Issuer() || stored.RefreshToken == "" {
		t.Errorf("stored session = %+v", stored)
	}
	if raw := readCredentialsFile(t); strings.Contains(raw, "token") {
		t.Errorf("credentials.json mentions a token: %s", raw)
	}

	token, err := accessToken(t, "sf")
	if err != nil || token != idp.AccessToken {
		t.Fatalf("AccessToken = %q, %v", token, err)
	}
	cred, _ := Get("sf")
	if !cred.WritePermission || cred.Password != "" || !cred.LogsIn() {
		t.Errorf("credential = %+v", cred)
	}
}

func TestSnowflakeAccessTokenRefreshesWithoutAPerson(t *testing.T) {
	idp, _ := snowflakeLogin(t)
	idp.ExpiresIn = 1 // inside the leeway at once, as a ten-minute token is by the eleventh
	idp.RotateRefresh = true
	addLogin(t, "sf", Credential{Account: testAccount})
	login(t, "sf")

	first, err := accessToken(t, "sf")
	if err != nil {
		t.Fatalf("AccessToken: %v", err)
	}
	second, err := accessToken(t, "sf")
	if err != nil {
		t.Fatalf("AccessToken after rotation: %v", err)
	}
	if first == second || idp.RefreshCount() != 2 {
		t.Errorf("tokens %q then %q after %d refreshes", first, second, idp.RefreshCount())
	}
}

func TestSnowflakeAccessTokenSaysWhenALoginIsNeeded(t *testing.T) {
	t.Run("nobody has logged in", func(t *testing.T) {
		snowflakeLogin(t)
		addLogin(t, "sf", Credential{Account: testAccount})
		_, err := accessToken(t, "sf")
		wantHuman(t, err, "agent-sql credential login sf")
	})
	t.Run("the refresh token is rejected", func(t *testing.T) {
		idp, _ := snowflakeLogin(t)
		idp.ExpiresIn = 1
		addLogin(t, "sf", Credential{Account: testAccount})
		login(t, "sf")
		idp.TokenError = "invalid_grant"
		_, err := accessToken(t, "sf")
		wantHuman(t, err, "agent-sql credential login sf")
	})
	t.Run("snowflake is unreachable", func(t *testing.T) {
		idp, _ := snowflakeLogin(t)
		idp.ExpiresIn = 1
		addLogin(t, "sf", Credential{Account: testAccount})
		login(t, "sf")
		idp.TokenError = "temporarily_unavailable"
		_, err := accessToken(t, "sf")
		wantFixableBy(t, err, errors.FixableByRetry, "Could not refresh")
	})
}

// A token is only ever handed to the account its login was for.
func TestSnowflakeSessionIsBoundToItsAccount(t *testing.T) {
	t.Run("a connection to another account", func(t *testing.T) {
		snowflakeLogin(t)
		addLogin(t, "sf", Credential{Account: testAccount})
		login(t, "sf")
		cred, _ := Get("sf")
		_, err := AccessToken("sf", *cred, "someone-else")
		wantHuman(t, err, "not \"someone-else\"")
	})
	t.Run("a session issued by another account", func(t *testing.T) {
		_, sessions := snowflakeLogin(t)
		addLogin(t, "sf", Credential{Account: testAccount})
		foreign, _ := json.Marshal(oauthclient.Session{
			AccessToken: "theirs", Issuer: "https://other.example", TokenEndpoint: "https://other.example/t",
		})
		sessions.items["sf"] = string(foreign)
		token, err := accessToken(t, "sf")
		if token != "" {
			t.Fatal("handed out another account's token")
		}
		wantHuman(t, err, "different account")
	})
	t.Run("re-adding the credential ends the login", func(t *testing.T) {
		_, sessions := snowflakeLogin(t)
		addLogin(t, "sf", Credential{Account: testAccount})
		login(t, "sf")
		addLogin(t, "sf", Credential{Account: testAccount, Role: "OTHER"})
		if _, kept := sessions.items["sf"]; kept {
			t.Error("the session survived the credential being replaced")
		}
	})
}

func TestSnowflakeLoginRefusesWhatItCannotKeep(t *testing.T) {
	t.Run("no keychain", func(t *testing.T) {
		idp, sessions := snowflakeLogin(t)
		sessions.status = keyring.Unavailable
		addLogin(t, "sf", Credential{Account: testAccount})
		_, err := Login(context.Background(), "sf", func(string) { t.Error("the browser was opened") })
		wantHuman(t, err, "never written to a file")
		if idp.AuthorizeQuery != nil {
			t.Error("the provider was contacted")
		}
	})
	t.Run("locked keychain", func(t *testing.T) {
		_, sessions := snowflakeLogin(t)
		addLogin(t, "sf", Credential{Account: testAccount})
		sessions.status = keyring.Locked
		_, err := Login(context.Background(), "sf", func(string) { t.Error("the browser was opened") })
		wantHuman(t, err, "locked")
	})
	t.Run("no refresh token issued", func(t *testing.T) {
		idp, sessions := snowflakeLogin(t)
		idp.RefreshToken = ""
		addLogin(t, "sf", Credential{Account: testAccount})
		_, err := Login(context.Background(), "sf", func(string) {})
		wantHuman(t, err, "no refresh token")
		if len(sessions.items) != 0 {
			t.Error("a session with no refresh token was kept")
		}
	})
	t.Run("a password credential", func(t *testing.T) {
		snowflakeLogin(t)
		if _, err := Store("pw", Credential{Username: "u", Password: "p"}); err != nil {
			t.Fatal(err)
		}
		_, err := Login(context.Background(), "pw", func(string) {})
		if err == nil || !strings.Contains(err.Error(), "nothing to log in to") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestSnowflakeLogoutAndRemoveForgetTheSession(t *testing.T) {
	_, sessions := snowflakeLogin(t)
	addLogin(t, "sf", Credential{Account: testAccount})

	if err := Logout(context.Background(), "sf"); err != nil {
		t.Fatalf("Logout with no session: %v", err)
	}
	login(t, "sf")
	if state := DescribeSession("sf"); state.Status != "logged in" || state.AccessTokenExpires.IsZero() {
		t.Errorf("state = %+v", state)
	}
	if err := Logout(context.Background(), "sf"); err != nil {
		t.Fatal(err)
	}
	if _, kept := sessions.items["sf"]; kept || DescribeSession("sf").Status != "logged out" {
		t.Error("the session survived a logout")
	}

	login(t, "sf")
	if err := Remove("sf"); err != nil {
		t.Fatal(err)
	}
	if _, kept := sessions.items["sf"]; kept {
		t.Error("the session survived its credential")
	}
}

// Replacing a password with a login must not leave the password behind in the
// keychain with nothing pointing at it.
func TestSnowflakeLoginReplacesAStoredPassword(t *testing.T) {
	snowflakeLogin(t)
	passwords := keychain.(*fakeKeychain)
	if _, err := Store("sf", Credential{Password: "a-pat"}); err != nil {
		t.Fatal(err)
	}
	addLogin(t, "sf", Credential{Account: testAccount})
	if _, kept := passwords.items["sf"]; kept {
		t.Error("the PAT is still in the keychain")
	}
	summary, _ := Describe("sf")
	if summary.Kind != KindSnowflakeOAuth || summary.Storage != StorageNone {
		t.Errorf("summary = %+v", summary)
	}
}

func TestSnowflakeProviderIsTheAccountsOwnEndpoints(t *testing.T) {
	provider, err := snowflakeProvider("myorg-myaccount")
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://myorg-myaccount.snowflakecomputing.com"
	if provider.Issuer != origin+"/oauth" || provider.AuthorizationEndpoint != origin+"/oauth/authorize" ||
		provider.TokenEndpoint != origin+"/oauth/token-request" || provider.DeviceAuthorizationEndpoint != "" {
		t.Errorf("provider = %+v", provider)
	}
	if _, err := snowflakeProvider("evil.example/"); err == nil {
		t.Error("an account that is not a hostname label was accepted")
	}
}

func readCredentialsFile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(credentialsPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A login that does not finish leaves things as they were: the session from
// before still stands, and nothing the provider issued is in the error.
func TestSnowflakeLoginThatFailsKeepsWhatWasThere(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(idp *oauthclienttest.IDP, sessions *fakeKeychain) context.Context
		want    string
	}{
		{"declined at the provider", func(idp *oauthclienttest.IDP, _ *fakeKeychain) context.Context {
			idp.AuthorizeError = "access_denied"
			return context.Background()
		}, "declined"},
		{"the code is not exchanged", func(idp *oauthclienttest.IDP, _ *fakeKeychain) context.Context {
			idp.TokenError = "invalid_grant"
			return context.Background()
		}, "did not complete"},
		{"the person gives up", func(*oauthclienttest.IDP, *fakeKeychain) context.Context {
			swap(t, &openBrowser, func(string) error { return nil })
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}, "did not complete"},
		{"the keychain refuses the session", func(_ *oauthclienttest.IDP, sessions *fakeKeychain) context.Context {
			sessions.setErr = stderrors.New("write permission denied")
			return context.Background()
		}, "could not be kept"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp, sessions := snowflakeLogin(t)
			addLogin(t, "sf", Credential{Account: testAccount})
			login(t, "sf")
			before := sessions.items["sf"]
			issuedBefore := idp.AccessToken

			ctx := tt.arrange(idp, sessions)
			_, err := Login(ctx, "sf", func(string) {})
			wantHuman(t, err, tt.want)
			if sessions.items["sf"] != before {
				t.Error("the earlier session was replaced or removed")
			}
			for _, secret := range []string{idp.AccessToken, idp.RefreshToken, issuedBefore} {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Errorf("the error carries a token: %v", err)
				}
			}
		})
	}
}

func TestSnowflakeSessionThatCannotBeRead(t *testing.T) {
	_, sessions := snowflakeLogin(t)
	addLogin(t, "sf", Credential{Account: testAccount})
	sessions.items["sf"] = "not json"

	token, err := accessToken(t, "sf")
	if token != "" {
		t.Fatal("a token came out of an unreadable session")
	}
	wantHuman(t, err, "agent-sql credential login sf")
	if state := DescribeSession("sf"); state.Status != "logged out" {
		t.Errorf("state = %+v", state)
	}

	login(t, "sf")
	if _, err := accessToken(t, "sf"); err != nil {
		t.Fatalf("a login over the unreadable session: %v", err)
	}

	sessions.items["sf"] = "not json"
	if err := Logout(context.Background(), "sf"); err != nil {
		t.Fatal(err)
	}
	if _, kept := sessions.items["sf"]; kept {
		t.Error("logout left the unreadable session behind")
	}
}

// With the keychain locked the session can be neither used nor forgotten, so
// nothing that depends on forgetting it goes ahead.
func TestSnowflakeSessionBehindALockedKeychain(t *testing.T) {
	_, sessions := snowflakeLogin(t)
	addLogin(t, "sf", Credential{Account: testAccount})
	login(t, "sf")
	sessions.status = keyring.Locked

	if _, err := accessToken(t, "sf"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Errorf("token function: %v", err)
	}
	if state := DescribeSession("sf"); state.Status != "unavailable" {
		t.Errorf("state = %+v", state)
	}
	if _, err := Store("sf", Credential{Kind: KindSnowflakeOAuth, Account: "someone-else"}); err == nil {
		t.Error("the credential was re-pointed while its old session could not be forgotten")
	}
	if cred, _ := Get("sf"); cred == nil || cred.Account != testAccount {
		t.Errorf("credential after the refused change = %+v", cred)
	}
	if err := Remove("sf"); err == nil {
		t.Error("the credential was removed while its session could not be")
	}
	if !Exists("sf") {
		t.Error("the credential is gone")
	}
}

// A password credential never had a session: storing or removing one must not
// leave login bookkeeping behind.
func TestPasswordCredentialsLeaveNoSessionLockFiles(t *testing.T) {
	snowflakeLogin(t)
	if _, err := Store("pw", Credential{Username: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := Remove("pw"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(config.ConfigDir(), "sessions")); len(entries) != 0 {
		t.Errorf("%d lock files were created", len(entries))
	}
}

func TestStoreRefusesALoginForSomethingThatIsNotAnAccount(t *testing.T) {
	snowflakeLogin(t)
	for _, account := range []string{"", "evil.example/", "a b"} {
		if _, err := Store("sf", Credential{Kind: KindSnowflakeOAuth, Account: account}); err == nil {
			t.Errorf("account %q was accepted", account)
		}
	}
	if Exists("sf") {
		t.Error("a credential was stored")
	}
}

func TestParseKind(t *testing.T) {
	tests := []struct {
		name, want string
		ok         bool
	}{
		{"", KindPassword, true},
		{"password", KindPassword, true},
		{"snowflake-oauth", KindSnowflakeOAuth, true},
		{"oidc", "", false},
		{"Password", "", false},
	}
	for _, tt := range tests {
		got, err := ParseKind(tt.name)
		if got != tt.want || (err == nil) != tt.ok {
			t.Errorf("ParseKind(%q) = %q, %v", tt.name, got, err)
		}
	}
}

// A kind written by a newer version is not a password with nothing in it.
func TestACredentialOfAnUnknownKindIsRefused(t *testing.T) {
	useKeychain(t, &fakeKeychain{status: keyring.Ready})
	err := updateIndex(func(entries map[string]indexEntry) error {
		entries["new"] = indexEntry{Kind: "something-newer"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cred, err := Get("new")
	if cred != nil {
		t.Fatalf("read as %+v", cred)
	}
	wantHuman(t, err, "something-newer")
	if summary, _ := Describe("new"); summary.LogsIn() {
		t.Error("described as a login")
	}
}
