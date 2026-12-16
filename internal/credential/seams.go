package credential

import oauthclient "github.com/shhac/lib-agent-oauth-client"

// LoginSeams replaces the parts of a Snowflake login that reach outside the
// process — the keychain, Snowflake itself, the browser — for the duration of
// a test in another package. Zero fields are left alone. It returns the
// function that puts everything back.
type LoginSeams struct {
	Sessions    oauthclient.SecretStore
	Provider    func(account string) (oauthclient.Provider, error)
	OpenBrowser func(authorizeURL string) error
	HTTP        *oauthclient.Client
}

func UseLoginSeams(seams LoginSeams) (restore func()) {
	previous := LoginSeams{Sessions: sessionKeychain, Provider: snowflakeProvider, OpenBrowser: openBrowser, HTTP: oauthHTTP}
	apply := func(s LoginSeams) {
		if s.Sessions != nil {
			sessionKeychain = s.Sessions
		}
		if s.Provider != nil {
			snowflakeProvider = s.Provider
		}
		if s.OpenBrowser != nil {
			openBrowser = s.OpenBrowser
		}
		if s.HTTP != nil {
			oauthHTTP = s.HTTP
		}
	}
	apply(seams)
	return func() { apply(previous) }
}
