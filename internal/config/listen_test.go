package config_test

import (
	"strings"
	"testing"

	"github.com/jonbaldie/myrest/internal/config"
)

func TestListenAddressComesFromTheEnvironmentOrTheDefaultBind(t *testing.T) {
	t.Parallel()

	if address := config.ListenAddress(config.Environment{}); address != "127.0.0.1:3000" {
		t.Errorf("ListenAddress = %q, want 127.0.0.1:3000", address)
	}
	chosen := config.Environment{"MYREST_LISTEN": "0.0.0.0:8080"}
	if address := config.ListenAddress(chosen); address != "0.0.0.0:8080" {
		t.Errorf("ListenAddress = %q, want 0.0.0.0:8080", address)
	}
}

func TestResolveListenReadsTLSAndInsecureOptIn(t *testing.T) {
	t.Parallel()

	resolved, err := config.ResolveListen(config.Environment{
		"MYREST_LISTEN":              "0.0.0.0:8443",
		"MYREST_TLS_CERT_FILE":       "/run/secrets/myrest.crt",
		"MYREST_TLS_KEY_FILE":        "/run/secrets/myrest.key",
		"MYREST_ALLOW_INSECURE_HTTP": "true",
	})
	if err != nil {
		t.Fatalf("ResolveListen: %v", err)
	}
	if resolved.Address != "0.0.0.0:8443" ||
		resolved.TLSCertFile != "/run/secrets/myrest.crt" ||
		resolved.TLSKeyFile != "/run/secrets/myrest.key" ||
		!resolved.AllowInsecureHTTP {
		t.Fatalf("resolved = %+v", resolved)
	}
}

func TestResolveListenRefusesIncompleteOrInvalidValuesWithoutEchoingThem(t *testing.T) {
	t.Parallel()

	cases := []config.Environment{
		{"MYREST_TLS_CERT_FILE": "/secret/cert.pem"},
		{"MYREST_TLS_KEY_FILE": "/secret/key.pem"},
		{"MYREST_ALLOW_INSECURE_HTTP": "private-value"},
	}
	for _, env := range cases {
		_, err := config.ResolveListen(env)
		if err == nil {
			t.Fatalf("ResolveListen accepted %v", env)
		}
		for _, secret := range []string{"cert.pem", "key.pem", "private-value"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error discloses %q: %v", secret, err)
			}
		}
	}
}
