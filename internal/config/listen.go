package config

import (
	"errors"
	"strconv"
)

// defaultListen is the address a myrest process binds when nobody sets one.
const defaultListen = "127.0.0.1:3000"

// ListenSettings are the process-level listener controls that stay outside the
// normative knob surface.
type ListenSettings struct {
	Address           string
	TLSCertFile       string
	TLSKeyFile        string
	AllowInsecureHTTP bool
}

// ResolveListen reads and checks the process-level listener controls.
func ResolveListen(env Environment) (ListenSettings, error) {
	settings := ListenSettings{
		Address:     ListenAddress(env),
		TLSCertFile: env["MYREST_TLS_CERT_FILE"],
		TLSKeyFile:  env["MYREST_TLS_KEY_FILE"],
	}
	if raw := env["MYREST_ALLOW_INSECURE_HTTP"]; raw != "" {
		allowed, err := strconv.ParseBool(raw)
		if err != nil {
			return ListenSettings{}, errors.New("MYREST_ALLOW_INSECURE_HTTP: the value is not true or false")
		}
		settings.AllowInsecureHTTP = allowed
	}
	if (settings.TLSCertFile == "") != (settings.TLSKeyFile == "") {
		return ListenSettings{}, errors.New("MYREST_TLS_CERT_FILE and MYREST_TLS_KEY_FILE must be set together")
	}
	return settings, nil
}

// ListenAddress is the address the process binds. A bind address is process
// tuning, so it stays off the normative surface: it has no knob, and a config
// file cannot hold it.
func ListenAddress(env Environment) string {
	if address := env["MYREST_LISTEN"]; address != "" {
		return address
	}
	return defaultListen
}
