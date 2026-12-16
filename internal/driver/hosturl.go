package driver

import (
	"net/url"
	"strings"
)

// HostURL is a host:port/database connection URL taken apart. Port stays a
// string because callers differ on what an unusable one means.
type HostURL struct {
	Host     string
	Port     string
	Database string
	Username string
	Password string
	Options  map[string]string
}

// ParseHostURL reads the URL grammar the host:port drivers share (postgres,
// cockroachdb, mysql, mariadb, mssql). It is the one definition of that
// grammar: storing a connection, displaying it and connecting to it all read
// a URL through here, so they cannot come to different conclusions about it.
func ParseHostURL(raw string) (HostURL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return HostURL{}, err
	}
	password, _ := u.User.Password()
	return HostURL{
		Host:     u.Hostname(),
		Port:     u.Port(),
		Database: strings.TrimPrefix(u.Path, "/"),
		Username: u.User.Username(),
		Password: password,
		Options:  QueryOptions(u.Query()),
	}, nil
}

// QueryOptions flattens a query string to one value per key, the first, or
// nil when there are none.
func QueryOptions(q url.Values) map[string]string {
	if len(q) == 0 {
		return nil
	}
	options := make(map[string]string, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			options[k] = vs[0]
		}
	}
	return options
}
