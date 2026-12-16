package resolve

import (
	"fmt"

	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
)

// parseAdHocURL reads a host-style URL given on the command line. Userinfo
// is kept because an ad-hoc URL legitimately carries credentials; only stored
// connections reject them. A malformed URL is an error rather than a silent
// fall back to localhost.
func parseAdHocURL(connStr string) (driver.HostURL, error) {
	u, err := driver.ParseHostURL(connStr)
	if err != nil {
		return driver.HostURL{}, errors.New(
			fmt.Sprintf("Invalid connection URL %q: %v", connStr, err),
			errors.FixableByHuman,
		)
	}
	if u.Host == "" {
		u.Host = "localhost"
	}
	return u, nil
}

// parsePort returns the integer form of s, or def if s is empty or
// cannot be parsed.
func parsePort(s string, def int) int {
	if s == "" {
		return def
	}
	var p int
	_, _ = fmt.Sscanf(s, "%d", &p)
	if p == 0 {
		return def
	}
	return p
}
