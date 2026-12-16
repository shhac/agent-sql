package config

import (
	"net/url"
	"sort"
	"strconv"

	"github.com/shhac/agent-sql/internal/driver"
)

// DisplayURL builds a human-readable connection URL from config fields.
// Never includes credentials -- only the connection target. Render-time only:
// it backfills empty host/port/database from c.URL and applies the per-driver
// default port so the listing reflects what would actually be used at connect
// time. Stored Options are appended as `?key=value&...` (alphabetized) for
// URL-form drivers. Storage is not modified.
func (c Connection) DisplayURL() string {
	base := c.displayBase()
	if c.Driver == "duckdb" {
		// duckdb has no URL form; never append a query string.
		return base
	}
	if q := optionsQueryString(c.Options); q != "" {
		return base + "?" + q
	}
	return base
}

// driverInfo returns the driver registry entry for c.Driver. Returns
// the zero Info if the stored driver string is unknown -- DisplayURL
// degrades gracefully to "<driver>://" rather than panicking.
func (c Connection) driverInfo() driver.Info {
	return driver.Lookup(driver.Driver(c.Driver))
}

// AsReceipt renders the curated public view of this connection for
// CLI output (used by `connection add`, `connection update`, and
// `connection list`). Raw storage fields (path, url) are intentionally
// omitted -- display_url is the canonical view and includes effective
// host:port + appended options. Empty strings, zero ints, and empty
// maps are dropped so the emitted JSON has no "host: \"\"" noise.
func (c Connection) AsReceipt(alias string, isDefault bool) map[string]any {
	out := map[string]any{
		"alias":       alias,
		"driver":      c.Driver,
		"default":     isDefault,
		"display_url": c.DisplayURL(),
	}
	if host := c.EffectiveHost(); host != "" {
		out["host"] = host
	}
	if port := c.EffectivePort(); port != 0 {
		out["port"] = port
	}
	if c.Database != "" {
		out["database"] = c.Database
	}
	if c.Credential != "" {
		out["credential"] = c.Credential
	}
	if len(c.Options) > 0 {
		out["options"] = c.Options
	}
	return out
}

func (c Connection) displayBase() string {
	info := c.driverInfo()
	if info.HostPort {
		host, port, db := c.Target()
		return hostPortDBURL(info.Scheme, host, port, db)
	}
	switch c.Driver {
	case "sqlite":
		if c.Path != "" {
			return "sqlite://" + c.Path
		}
		return "sqlite://"
	case "duckdb":
		if c.Path != "" {
			return "duckdb://" + c.Path
		}
		return "duckdb://"
	case "snowflake":
		u := "snowflake://"
		if c.Account != "" {
			u += c.Account
		}
		if c.Database != "" {
			u += "/" + c.Database
		}
		if c.Schema != "" {
			u += "/" + c.Schema
		}
		return u
	default:
		return c.Driver + "://"
	}
}

// optionsQueryString renders an options map as a deterministically-ordered
// `key=value&...` string (URL-encoded). Empty map → "".
func optionsQueryString(opts map[string]string) string {
	if len(opts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	v := url.Values{}
	for _, k := range keys {
		v.Set(k, opts[k])
	}
	return v.Encode()
}

// Target is where a host:port connection points: the stored fields, with any
// that are missing read from the stored URL, and the driver's default port.
// Display and connect both call it, so a listing shows what a query will reach.
func (c Connection) Target() (host string, port int, database string) {
	host, port, database = c.Host, c.Port, c.Database
	if host == "" {
		if u, err := driver.ParseHostURL(c.URL); err == nil {
			host = u.Host
			if port == 0 {
				port, _ = strconv.Atoi(u.Port)
			}
			if database == "" {
				database = u.Database
			}
		}
	}
	if port == 0 {
		port = c.driverInfo().DefaultPort
	}
	return host, port, database
}

// EffectiveHost returns the connection's host for display, derived the same
// way as DisplayURL: stored Host, then parsed from URL. For drivers where
// "host" doesn't apply (sqlite, duckdb), returns "". For snowflake, returns
// the account identifier.
func (c Connection) EffectiveHost() string {
	if c.driverInfo().HostPort {
		host, _, _ := c.Target()
		return host
	}
	if c.Driver == "snowflake" {
		return c.Account
	}
	return ""
}

// EffectivePort returns the connect-time port for host:port drivers: stored
// Port, then parsed from URL, then the per-driver default. Returns 0 for
// drivers without a port (sqlite, duckdb, snowflake).
func (c Connection) EffectivePort() int {
	if c.driverInfo().HostPort {
		_, port, _ := c.Target()
		return port
	}
	return 0
}

func hostPortDBURL(scheme, host string, port int, database string) string {
	u := scheme + "://"
	if host != "" {
		u += host
	}
	if port != 0 {
		u += ":" + strconv.Itoa(port)
	}
	if database != "" {
		u += "/" + database
	}
	return u
}
