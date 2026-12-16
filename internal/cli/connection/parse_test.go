package connection

import (
	"strings"
	"testing"

	"github.com/shhac/agent-sql/internal/config"
)

func TestParseGenericURL(t *testing.T) {
	tests := []struct {
		name     string
		connStr  string
		wantHost string
		wantPort string
		wantDB   string
	}{
		{
			name:     "standard postgres URL",
			connStr:  "postgres://user:pass@db.example.com:5432/myapp",
			wantHost: "db.example.com",
			wantPort: "5432",
			wantDB:   "myapp",
		},
		{
			name:     "URL with port",
			connStr:  "mysql://user:pass@localhost:3306/testdb",
			wantHost: "localhost",
			wantPort: "3306",
			wantDB:   "testdb",
		},
		{
			name:     "missing port",
			connStr:  "postgres://user:pass@myhost/mydb",
			wantHost: "myhost",
			wantPort: "",
			wantDB:   "mydb",
		},
		{
			name:     "URL-encoded password",
			connStr:  "postgres://user:p%40ss%23word@host:5432/db",
			wantHost: "host",
			wantPort: "5432",
			wantDB:   "db",
		},
		{
			name:     "mssql URL",
			connStr:  "mssql://sa:pass@sqlserver.local:1433/proddb",
			wantHost: "sqlserver.local",
			wantPort: "1433",
			wantDB:   "proddb",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := parseGenericURL(tt.connStr)
			if p.URL != tt.connStr {
				t.Errorf("URL = %q, want %q", p.URL, tt.connStr)
			}
			if p.Host != tt.wantHost {
				t.Errorf("Host = %q, want %q", p.Host, tt.wantHost)
			}
			if p.Port != tt.wantPort {
				t.Errorf("Port = %q, want %q", p.Port, tt.wantPort)
			}
			if p.Database != tt.wantDB {
				t.Errorf("Database = %q, want %q", p.Database, tt.wantDB)
			}
		})
	}
}

func TestParseSnowflakeURL(t *testing.T) {
	tests := []struct {
		name          string
		connStr       string
		wantAccount   string
		wantDB        string
		wantSchema    string
		wantWarehouse string
		wantRole      string
	}{
		{
			name:          "full URL with warehouse and role",
			connStr:       "snowflake://org-acct/MYDB/PUBLIC?warehouse=COMPUTE_WH&role=ANALYST",
			wantAccount:   "org-acct",
			wantDB:        "MYDB",
			wantSchema:    "PUBLIC",
			wantWarehouse: "COMPUTE_WH",
			wantRole:      "ANALYST",
		},
		{
			name:        "minimal URL",
			connStr:     "snowflake://myaccount/DB",
			wantAccount: "myaccount",
			wantDB:      "DB",
			wantSchema:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := parseSnowflakeURL(tt.connStr)
			if p.URL != tt.connStr {
				t.Errorf("URL = %q, want %q", p.URL, tt.connStr)
			}
			if p.Account != tt.wantAccount {
				t.Errorf("Account = %q, want %q", p.Account, tt.wantAccount)
			}
			if p.Database != tt.wantDB {
				t.Errorf("Database = %q, want %q", p.Database, tt.wantDB)
			}
			if p.Schema != tt.wantSchema {
				t.Errorf("Schema = %q, want %q", p.Schema, tt.wantSchema)
			}
			if p.Warehouse != tt.wantWarehouse {
				t.Errorf("Warehouse = %q, want %q", p.Warehouse, tt.wantWarehouse)
			}
			if p.Role != tt.wantRole {
				t.Errorf("Role = %q, want %q", p.Role, tt.wantRole)
			}
		})
	}
}

func TestParseOptionFlags(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    map[string]string
		wantErr bool
	}{
		{"empty", nil, nil, false},
		{"single", []string{"sslmode=require"}, map[string]string{"sslmode": "require"}, false},
		{"multiple", []string{"a=1", "b=2"}, map[string]string{"a": "1", "b": "2"}, false},
		{"value with equals", []string{"options=-csearch_path=public"}, map[string]string{"options": "-csearch_path=public"}, false},
		{"missing equals errors", []string{"sslmode"}, nil, true},
		{"empty key errors", []string{"=value"}, nil, true},
		{"last duplicate wins", []string{"a=1", "a=2"}, map[string]string{"a": "2"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseOptionFlags(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
			if !mapsEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseGenericURLIPv6Host(t *testing.T) {
	p := parseGenericURL("postgres://[::1]:5432/db")
	if p.Host != "::1" {
		t.Errorf("Host = %q, want \"::1\" (brackets stripped by url.Hostname)", p.Host)
	}
	if p.Port != "5432" {
		t.Errorf("Port = %q, want \"5432\"", p.Port)
	}
	if p.Database != "db" {
		t.Errorf("Database = %q, want \"db\"", p.Database)
	}
}

func TestParseGenericURLPercentEncodedOption(t *testing.T) {
	p := parseGenericURL("postgres://h/db?application_name=agent%20sql")
	if p.Options["application_name"] != "agent sql" {
		t.Errorf("Options[application_name] = %q, want \"agent sql\" (percent-decoded by url.Query)", p.Options["application_name"])
	}
}

func TestParseGenericURLValueContainingAmpersand(t *testing.T) {
	// Encoded `&` in value via %26: should stay as a single value, not
	// split into a separate key.
	p := parseGenericURL("postgres://h/db?tag=foo%26bar")
	if p.Options["tag"] != "foo&bar" {
		t.Errorf("Options[tag] = %q, want \"foo&bar\"", p.Options["tag"])
	}
	if _, exists := p.Options["bar"]; exists {
		t.Error("`&` in encoded value must not produce a phantom key")
	}
}

func TestParseGenericURLEmptySegmentsIgnored(t *testing.T) {
	// Trailing `&` and `&&` are tolerated by url.Parse and produce no
	// spurious empty-key entries.
	p := parseGenericURL("postgres://h/db?sslmode=require&&application_name=foo&")
	if p.Options["sslmode"] != "require" {
		t.Errorf("sslmode lost: %v", p.Options)
	}
	if p.Options["application_name"] != "foo" {
		t.Errorf("application_name lost: %v", p.Options)
	}
	if _, exists := p.Options[""]; exists {
		t.Error("empty key should not appear in options")
	}
}

func TestParseGenericURLOptions(t *testing.T) {
	p := parseGenericURL("postgres://h:5432/db?sslmode=require&application_name=foo")
	want := map[string]string{"sslmode": "require", "application_name": "foo"}
	if !mapsEqual(p.Options, want) {
		t.Errorf("Options = %v, want %v", p.Options, want)
	}
}

func TestParseSnowflakeURLOptions(t *testing.T) {
	p := parseSnowflakeURL("snowflake://acct/DB/PUBLIC?warehouse=WH&role=ANALYST&query_tag=foo&timezone=UTC")
	if p.Warehouse != "WH" || p.Role != "ANALYST" {
		t.Errorf("warehouse/role not lifted to first-class fields: %s/%s", p.Warehouse, p.Role)
	}
	want := map[string]string{"query_tag": "foo", "timezone": "UTC"}
	if !mapsEqual(p.Options, want) {
		t.Errorf("Options = %v, want %v (warehouse/role should not be in options)", p.Options, want)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestStripURLCredentials(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		want     string
		hadCreds bool
		user     string
	}{
		{"pg with user:pass", "postgres://user:secret@host:5432/db", "postgres://host:5432/db", true, "user"},
		{"pg with user only", "postgres://user@host:5432/db", "postgres://host:5432/db", true, "user"},
		{"pg without creds unchanged", "postgres://host:5432/db", "postgres://host:5432/db", false, ""},
		{"mssql with creds", "mssql://sa:p%40ss@sqlhost/proddb", "mssql://sqlhost/proddb", true, "sa"},
		{"snowflake URL has no userinfo", "snowflake://acct/DB?warehouse=WH", "snowflake://acct/DB?warehouse=WH", false, ""},
		{"empty input", "", "", false, ""},
		{"file path is left alone", "/tmp/data.db", "/tmp/data.db", false, ""},
		{"preserves query string", "postgres://u:p@h:5432/db?sslmode=require", "postgres://h:5432/db?sslmode=require", true, "u"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, had, user, err := stripURLCredentials(tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("cleaned = %q, want %q", got, tc.want)
			}
			if had != tc.hadCreds {
				t.Errorf("hadCreds = %v, want %v", had, tc.hadCreds)
			}
			if user != tc.user {
				t.Errorf("user = %q, want %q", user, tc.user)
			}
		})
	}
}

func TestResolveDriver(t *testing.T) {
	tests := []struct {
		name       string
		driverFlag string
		url        string
		path       string
		want       string
	}{
		{"from --driver flag", "pg", "", "", "pg"},
		{"from postgres URL", "", "postgres://host/db", "", "pg"},
		{"from mysql URL", "", "mysql://host/db", "", "mysql"},
		{"from mssql URL", "", "mssql://host/db", "", "mssql"},
		{"from .db file extension", "", "", "data.db", "sqlite"},
		{"from .duckdb file extension", "", "", "data.duckdb", "duckdb"},
		{"flag overrides URL", "mysql", "postgres://host/db", "", "mysql"},
		{"unknown path defaults to sqlite", "", "", "myfile.xyz", "sqlite"},
		{"empty everything", "", "", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveDriver(tt.driverFlag, tt.url, tt.path)
			if got != tt.want {
				t.Errorf("resolveDriver(%q, %q, %q) = %q, want %q",
					tt.driverFlag, tt.url, tt.path, got, tt.want)
			}
		})
	}
}

// The inputs here do not parse as URLs, mostly because of an unescaped
// character in the password. Treating "does not parse" as "has no
// credentials" would save each of them, password included, to plaintext config.
var unparseableWithPassword = []string{
	"postgres://user:p^ss{w}@host/db",
	"postgres://user:pa%zzword@host/db",
	"postgres://user:pa/ss@host/db",
	"postgres://user:pa ss@host/db",
}

func TestStripURLCredentialsFailsClosedOnAnUnparseableURL(t *testing.T) {
	for _, in := range unparseableWithPassword {
		t.Run(in, func(t *testing.T) {
			cleaned, _, _, err := stripURLCredentials(in)
			if err == nil {
				t.Fatalf("accepted as credential-free; cleaned = %q", cleaned)
			}
			if cleaned != "" {
				t.Errorf("cleaned = %q, want nothing returned alongside the error", cleaned)
			}
		})
	}
}

func TestAddNeverStoresAnEmbeddedPassword(t *testing.T) {
	inputs := append([]string{
		"postgres://user:secretpw@host/app.db",
		"mysql://user:secretpw@host/data.sqlite",
	}, unparseableWithPassword...)
	for _, connStr := range inputs {
		for _, credName := range []string{"", "pg-cred"} {
			t.Run(connStr+" cred="+credName, func(t *testing.T) {
				conn, _, err := buildConnectionFromAddArgs(addInputs{Alias: "db", ConnString: connStr, CredName: credName})
				stored := conn.URL + conn.Path + conn.Host + conn.Database
				for _, secret := range []string{"secretpw", "p^ss", "pa%zz", "pa/ss", "pa ss"} {
					if strings.Contains(stored, secret) {
						t.Errorf("stored connection carries the password: %+v", conn)
					}
				}
				if credName == "" && err == nil {
					t.Error("accepted with no credential to hold the password")
				}
				if err != nil && strings.Contains(err.Error(), "secretpw") {
					t.Errorf("error quotes the password: %v", err)
				}
			})
		}
	}
}

func TestUpdateURLFailsClosedOnAnUnparseableURL(t *testing.T) {
	for _, in := range unparseableWithPassword {
		existing := config.Connection{Driver: "pg", Host: "h", Credential: "pg-cred"}
		if _, err := applyURLUpdate(&existing, in, "db", "", false); err == nil {
			t.Errorf("%s: accepted; URL now %q", in, existing.URL)
		}
		if existing.URL != "" {
			t.Errorf("%s: URL was written despite the refusal", in)
		}
	}
}
