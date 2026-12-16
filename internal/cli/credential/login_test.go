package credential

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/shhac/agent-sql/internal/credential"
	"github.com/shhac/agent-sql/internal/testutil"
)

// run executes one credential command and returns what it printed and the
// error it returned.
func run(t *testing.T, args ...string) (stdout string, err error) {
	t.Helper()
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	previous := os.Stdout
	os.Stdout = w
	root := testRoot(t)
	root.SetArgs(append([]string{"credential"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err = root.Execute()
	_ = w.Close()
	os.Stdout = previous
	out, _ := io.ReadAll(r)
	return string(out), err
}

func TestAddSnowflakeLogin(t *testing.T) {
	testutil.IsolateConfig(t)

	out, err := run(t, "add", "sf", "--kind", "snowflake-oauth", "--account", "myorg-acct", "--role", "ANALYST", "--write")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatalf("receipt %q: %v", out, err)
	}
	if receipt["kind"] != "snowflake-oauth" || receipt["storage"] != "none" || receipt["account"] != "myorg-acct" ||
		!strings.Contains(receipt["hint"].(string), "credential login sf") {
		t.Errorf("receipt = %v", receipt)
	}
	got := mustGet(t, "sf")
	want := credential.Credential{Kind: credential.KindSnowflakeOAuth, Account: "myorg-acct", Role: "ANALYST", WritePermission: true}
	if got == nil || *got != want {
		t.Errorf("stored %+v, want %+v", got, want)
	}

	out, err = run(t, "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &row); err != nil {
		t.Fatalf("list row %q: %v", out, err)
	}
	if row["kind"] != "snowflake-oauth" || row["account"] != "myorg-acct" || row["role"] != "ANALYST" || row["session"] == nil {
		t.Errorf("list row = %v", row)
	}
	if _, has := row["password"]; has {
		t.Errorf("a credential with no secret was listed with a password field: %v", row)
	}
}

func TestAddRefusesFlagsThatDoNotFitTheKind(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"login without an account", []string{"add", "sf", "--kind", "snowflake-oauth"}, "needs --account"},
		{"login with a password", []string{"add", "sf", "--kind", "snowflake-oauth", "--account", "a", "--password", "p"}, "holds no username or password"},
		{"login with a form", []string{"add", "sf", "--kind", "snowflake-oauth", "--account", "a", "--form"}, "holds no username or password"},
		{"login with a bad account", []string{"add", "sf", "--kind", "snowflake-oauth", "--account", "evil.example/"}, "not an account identifier"},
		{"password with an account", []string{"add", "pw", "--password", "p", "--account", "a"}, "belong to --kind snowflake-oauth"},
		{"unknown kind", []string{"add", "x", "--kind", "oidc"}, "Unknown credential kind"},
		{"login for a credential that does not exist", []string{"login", "pw"}, "Credential not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.IsolateConfig(t)
			_, err := run(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
			if len(credential.List()) != 0 {
				t.Errorf("a credential was stored: %v", credential.List())
			}
		})
	}
}

// With no keychain there is no session to forget, which is what was asked for.
func TestLogoutWithNoKeychainSucceeds(t *testing.T) {
	testutil.IsolateConfig(t)
	if _, err := run(t, "add", "sf", "--kind", "snowflake-oauth", "--account", "a"); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "logout", "sf"); err != nil || !strings.Contains(out, "logged out") {
		t.Fatalf("logout = %q, %v", out, err)
	}
}

func TestLogoutOfAPasswordCredentialIsRefused(t *testing.T) {
	testutil.IsolateConfig(t)
	if _, err := run(t, "add", "pw", "--username", "u", "--password", "p"); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"login", "logout"} {
		if _, err := run(t, verb, "pw"); err == nil || !strings.Contains(err.Error(), "nothing to log in to") {
			t.Errorf("%s = %v", verb, err)
		}
	}
}
