package snowflake

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
)

func TestOrigin(t *testing.T) {
	tests := []struct {
		account, want string
	}{
		{"myorg-myaccount", "https://myorg-myaccount.snowflakecomputing.com"},
		{"xy12345.eu-west-1", "https://xy12345.eu-west-1.snowflakecomputing.com"},
		{"my_org-acct", "https://my_org-acct.snowflakecomputing.com"},
		{"", ""},
		{"evil.example/", ""},
		{"evil.example#", ""},
		{"user@evil.example", ""},
		{"evil.example:443", ""},
		{"a b", ""},
		{"-leading", ""},
	}
	for _, tt := range tests {
		got, err := Origin(tt.account)
		if got != tt.want || (tt.want == "") != (err != nil) {
			t.Errorf("Origin(%q) = %q, %v; want %q", tt.account, got, err, tt.want)
		}
	}
}

func TestConnectRefusesAnAccountThatIsNotAHostname(t *testing.T) {
	if _, err := Connect(Opts{Account: "evil.example/", Auth: PAT("tok")}); err == nil {
		t.Fatal("a token would have been sent to a host of the caller's choosing")
	}
}

// An OAuth access token outlives few statements, so every request — the
// polls of an async statement included — asks for the current one.
func TestEveryRequestAsksForACurrentToken(t *testing.T) {
	var issued atomic.Int32
	var seen []string
	scale := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization")+" "+r.Header.Get("X-Snowflake-Authorization-Token-Type"))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(apiResponse{Code: "333334", StatementHandle: "h1"})
			return
		}
		one := "1"
		_ = json.NewEncoder(w).Encode(apiResponse{
			ResultSetMetaData: &resultMetadata{NumRows: 1, RowType: []columnType{{Name: "N", Type: "fixed", Scale: &scale}}},
			Data:              [][]*string{{&one}},
		})
	}))
	defer server.Close()

	conn := &snowflakeConn{
		baseURL: server.URL, defaultSchema: "PUBLIC", client: server.Client(),
		auth: Auth{Type: TokenTypeOAuth, Token: func(context.Context) (string, error) {
			return "token-" + strconv.Itoa(int(issued.Add(1))), nil
		}},
	}
	if _, err := conn.Query(context.Background(), "SELECT 1", driver.QueryOpts{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"Bearer token-1 OAUTH", "Bearer token-2 OAUTH"}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Errorf("requests carried %q, want %q", seen, want)
	}
}

// "Log in again" is not a transport failure. Retrying it would say the same
// thing four times, seven seconds later.
func TestATokenThatCannotBeHadIsNotRetried(t *testing.T) {
	var requests, asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()

	needsLogin := errors.New("Credential \"sf\" is not logged in to Snowflake.", errors.FixableByHuman)
	conn := &snowflakeConn{
		baseURL: server.URL, defaultSchema: "PUBLIC", client: server.Client(),
		auth: Auth{Type: TokenTypeOAuth, Token: func(context.Context) (string, error) {
			asked.Add(1)
			return "", needsLogin
		}},
	}
	_, err := conn.Query(context.Background(), "SELECT 1", driver.QueryOpts{})
	var qerr *errors.QueryError
	if !stderrors.As(err, &qerr) || qerr != needsLogin {
		t.Fatalf("err = %v, want the login error unchanged", err)
	}
	if asked.Load() != 1 || requests.Load() != 0 {
		t.Errorf("asked for a token %d times and made %d requests", asked.Load(), requests.Load())
	}
}
