// Package mysqldb speaks to MySQL for myrest: it opens pooled connections as
// the authenticator, activates a database role for one request, reads catalog
// data for the schema cache, and reads the rows of a resource.
package mysqldb

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// defaultPort is the MySQL port a db-uri without a port means.
const defaultPort = "3306"

// dataSourceName turns a db-uri (the MySQL authenticator URI) into the data
// source name the MySQL driver reads.
func dataSourceName(uri string) (string, error) {
	parsed, err := url.Parse(uri)
	if err != nil {
		return "", errors.New("db-uri: invalid URI syntax")
	}
	if parsed.Scheme != "mysql" {
		return "", errors.New("db-uri: the scheme must be mysql")
	}
	if parsed.User.Username() == "" {
		return "", errors.New("db-uri: the authenticator user is missing")
	}
	if parsed.Host == "" {
		return "", errors.New("db-uri: the host is missing")
	}

	password, _ := parsed.User.Password()

	// The driver gives a DATE or a DATETIME as a time value, which JSON can
	// hold. An operator who wrote the parameter keeps their own value.
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "", errors.New("db-uri: invalid query syntax")
	}
	if !query.Has("parseTime") {
		query.Set("parseTime", "true")
	}
	if err := requireRemoteTLS(parsed.Hostname(), query); err != nil {
		return "", err
	}

	return fmt.Sprintf(
		"%s:%s@tcp(%s)/%s?%s",
		parsed.User.Username(),
		password,
		hostWithPort(parsed.Host),
		strings.TrimPrefix(parsed.Path, "/"),
		query.Encode(),
	), nil
}

func requireRemoteTLS(host string, query url.Values) error {
	if isLoopbackHost(host) {
		return nil
	}
	fallbackValues := query["allowFallbackToPlaintext"]
	if len(fallbackValues) > 1 {
		return errors.New("db-uri: a non-loopback host cannot repeat allowFallbackToPlaintext")
	}
	for _, value := range fallbackValues {
		if value == "1" || strings.EqualFold(value, "true") {
			return errors.New("db-uri: a non-loopback host cannot enable allowFallbackToPlaintext")
		}
	}
	tlsValues := query["tls"]
	switch {
	case len(tlsValues) == 0:
		query.Set("tls", "true")
	case len(tlsValues) != 1 || !strings.EqualFold(tlsValues[0], "true"):
		return errors.New("db-uri: a non-loopback host requires certificate-verified TLS (tls=true)")
	default:
		query.Set("tls", "true")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// hostWithPort adds the MySQL port to a host that carries none.
func hostWithPort(host string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	// url keeps a literal IPv6 address bracketed, but JoinHostPort adds the
	// brackets itself. Handing it the bare address keeps one wrap, not two.
	return net.JoinHostPort(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"), defaultPort)
}
