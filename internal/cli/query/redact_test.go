package query

import (
	"strings"
	"testing"
)

func TestRedactConn(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"nothing given", "", "(from env/config)"},
		{"an alias", "prod", "prod"},
		{"a file path", "./data.db", "./data.db"},
		{"a URL with a password", "postgres://u:secret@h/d", "postgres://u:%2A%2A%2A@h/d"},
		{"a URL with only a user", "postgres://u@h/d", "postgres://u@h/d"},
		{"a URL with no userinfo", "postgres://h/d", "postgres://h/d"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactConn(tt.in); got != tt.want {
				t.Errorf("redactConn(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestRedactConnWithholdsAnUnparseableURL(t *testing.T) {
	for _, in := range []string{
		"postgres://user:p^ss{w}@host/db",
		"postgres://user:pa%zzword@host/db",
		"postgres://user:pa/ss@host/db",
		"postgres://user:pa ss@host/db",
	} {
		got := redactConn(in)
		for _, secret := range []string{"p^ss", "pa%zz", "pa/ss", "pa ss"} {
			if strings.Contains(got, secret) {
				t.Errorf("redactConn(%q) = %q, which shows the password", in, got)
			}
		}
	}
}
