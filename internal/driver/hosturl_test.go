package driver

import (
	"maps"
	"net/url"
	"testing"
)

func TestParseHostURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want HostURL
	}{
		{"everything", "postgres://u:p%40ss@db.example:6543/app?sslmode=require&x=1&x=2",
			HostURL{Host: "db.example", Port: "6543", Database: "app", Username: "u", Password: "p@ss",
				Options: map[string]string{"sslmode": "require", "x": "1"}}},
		{"host only", "mysql://h", HostURL{Host: "h"}},
		{"ipv6", "postgres://[::1]:5432/db", HostURL{Host: "::1", Port: "5432", Database: "db"}},
		{"no host", "postgres:///mydb", HostURL{Database: "mydb"}},
		{"user only", "mssql://sa@h/d", HostURL{Host: "h", Database: "d", Username: "sa"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseHostURL(tt.raw)
			if err != nil {
				t.Fatalf("ParseHostURL: %v", err)
			}
			if got.Host != tt.want.Host || got.Port != tt.want.Port || got.Database != tt.want.Database ||
				got.Username != tt.want.Username || got.Password != tt.want.Password ||
				!maps.Equal(got.Options, tt.want.Options) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
	if _, err := ParseHostURL("postgres://[invalid"); err == nil {
		t.Error("a malformed URL parsed")
	}
}

func TestQueryOptionsIsNilWhenEmpty(t *testing.T) {
	if got := QueryOptions(url.Values{}); got != nil {
		t.Errorf("QueryOptions = %v, want nil so a stored connection gains no empty map", got)
	}
}
