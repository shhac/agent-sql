package credential

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/url"
	"os"
	"strings"
	"testing"

	keyring "github.com/shhac/lib-agent-keyring"
	oauthclient "github.com/shhac/lib-agent-oauth-client"
	"github.com/shhac/lib-agent-oauth-client/oauthclienttest"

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

	restore := UseLoginSeams(LoginSeams{
		Sessions: sessions,
		HTTP:     &oauthclient.Client{HTTP: idp.Client()},
		Provider: func(account string) (oauthclient.Provider, error) {
			if account != testAccount {
				return oauthclient.Provider{Issuer: "https://" + account + ".example", TokenEndpoint: "https://" + account + ".example/t"}, nil
			}
			return oauthclient.Provider{
				Issuer: idp.Issuer(), AuthorizationEndpoint: idp.AuthorizeEndpoint(), TokenEndpoint: idp.TokenEndpoint(),
			}, nil
		},
		OpenBrowser: func(authorizeURL string) error {
			go func() {
				resp, err := idp.Client().Get(authorizeURL)
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})
	t.Cleanup(restore)
	return idp, sessions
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
	var qerr *errors.QueryError
	if !stderrors.As(err, &qerr) || qerr.FixableBy != errors.FixableByHuman {
		t.Fatalf("err = %v, want a human-fixable error", err)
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
		var qerr *errors.QueryError
		if !stderrors.As(err, &qerr) || qerr.FixableBy != errors.FixableByRetry {
			t.Fatalf("err = %v, want a retryable error, not \"log in again\"", err)
		}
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
	restore := UseLoginSeams(LoginSeams{})
	restore()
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
