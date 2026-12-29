package mysqldb

import (
	"net/url"
	"strings"
	"testing"
)

func TestDataSourceNameReadsAnAuthenticatorURI(t *testing.T) {
	t.Parallel()

	name, err := dataSourceName("mysql://authenticator:secret@127.0.0.1:3307/")
	if err != nil {
		t.Fatalf("dataSourceName: %v", err)
	}
	if want := "authenticator:secret@tcp(127.0.0.1:3307)/?parseTime=true"; name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
}

func TestDataSourceNameAddsTheMySQLPort(t *testing.T) {
	t.Parallel()

	name, err := dataSourceName("mysql://authenticator:secret@db.example/")
	if err != nil {
		t.Fatalf("dataSourceName: %v", err)
	}
	if want := "authenticator:secret@tcp(db.example:3306)/?parseTime=true&tls=true"; name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
}

func TestDataSourceNameKeepsLoopbackURIQueryValues(t *testing.T) {
	t.Parallel()

	name, err := dataSourceName("mysql://authenticator@127.0.0.1:3306/?tls=skip-verify")
	if err != nil {
		t.Fatalf("dataSourceName: %v", err)
	}
	if want := "authenticator:@tcp(127.0.0.1:3306)/?parseTime=true&tls=skip-verify"; name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
}

func TestDataSourceNameSecuresRemoteTransport(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		query     string
		wantTLS   string
		wantError bool
	}{
		{name: "defaults to verified TLS", wantTLS: "true"},
		{name: "keeps verified TLS", query: "tls=true", wantTLS: "true"},
		{name: "refuses no TLS", query: "tls=false", wantError: true},
		{name: "refuses skip verify", query: "tls=skip-verify", wantError: true},
		{name: "refuses downgrade", query: "tls=preferred", wantError: true},
		{name: "refuses custom mode", query: "tls=custom", wantError: true},
		{name: "refuses duplicate modes", query: "tls=true&tls=false", wantError: true},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()

			uri := "mysql://authenticator:secret@db.example:3307/"
			if one.query != "" {
				uri += "?" + one.query
			}
			name, err := dataSourceName(uri)
			if one.wantError {
				if err == nil {
					t.Fatalf("dataSourceName accepted %q", uri)
				}
				return
			}
			if err != nil {
				t.Fatalf("dataSourceName: %v", err)
			}
			_, rawQuery, found := strings.Cut(name, "?")
			if !found {
				t.Fatalf("name %q has no DSN query", name)
			}
			values, err := url.ParseQuery(rawQuery)
			if err != nil {
				t.Fatalf("parse DSN query: %v", err)
			}
			if got := values.Get("tls"); got != one.wantTLS {
				t.Fatalf("tls = %q, want %q", got, one.wantTLS)
			}
		})
	}
}

func TestOpenRejectsRemoteTLSFallback(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		query string
	}{
		{name: "true", query: "tls=true&allowFallbackToPlaintext=true"},
		{name: "uppercase", query: "tls=true&allowFallbackToPlaintext=TRUE"},
		{name: "numeric", query: "tls=true&allowFallbackToPlaintext=1"},
		{name: "mixed case", query: "tls=true&allowFallbackToPlaintext=TrUe"},
		{
			name:  "truthy duplicate first",
			query: "tls=true&allowFallbackToPlaintext=true&allowFallbackToPlaintext=false",
		},
		{
			name:  "truthy duplicate last",
			query: "tls=true&allowFallbackToPlaintext=false&allowFallbackToPlaintext=true",
		},
		{name: "implicit TLS", query: "allowFallbackToPlaintext=true"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()

			uri := "mysql://authenticator:database-password@192.0.2.1/?" +
				"timeout=1ms&" + one.query
			pool, err := Open(uri)
			if pool != nil {
				_ = pool.Close()
			}
			if err == nil {
				t.Fatalf("Open accepted %q", one.query)
			}
			if !strings.Contains(err.Error(), "allowFallbackToPlaintext") {
				t.Fatalf("error %q does not name allowFallbackToPlaintext", err)
			}
			if strings.Contains(err.Error(), "database-password") {
				t.Fatalf("error discloses the database password: %v", err)
			}
		})
	}
}

func TestDataSourceNameKeepsLoopbackTransportPermissive(t *testing.T) {
	t.Parallel()

	for _, host := range []string{"127.0.0.1", "localhost", "[::1]"} {
		t.Run(host, func(t *testing.T) {
			t.Parallel()

			uri := "mysql://authenticator:secret@" + host + "/?tls=skip-verify"
			name, err := dataSourceName(uri)
			if err != nil {
				t.Fatalf("dataSourceName: %v", err)
			}
			if !strings.Contains(name, "tls=skip-verify") {
				t.Fatalf("name %q does not keep the loopback TLS mode", name)
			}
		})
	}
}

// A literal IPv6 host that carries no port gets the default port once, not a
// second pair of brackets.
func TestDataSourceNameAddsTheMySQLPortToABracketedIPv6Host(t *testing.T) {
	t.Parallel()

	name, err := dataSourceName("mysql://authenticator:secret@[::1]/")
	if err != nil {
		t.Fatalf("dataSourceName: %v", err)
	}
	if want := "authenticator:secret@tcp([::1]:3306)/?parseTime=true"; name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
}

// A literal IPv6 host that already carries a port stays as it is.
func TestDataSourceNameKeepsThePortOfABracketedIPv6Host(t *testing.T) {
	t.Parallel()

	name, err := dataSourceName("mysql://authenticator:secret@[::1]:3307/")
	if err != nil {
		t.Fatalf("dataSourceName: %v", err)
	}
	if want := "authenticator:secret@tcp([::1]:3307)/?parseTime=true"; name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
}

// The operator, not myrest, owns a parameter the db-uri already carries.
func TestDataSourceNameKeepsTheParseTimeOfTheOperator(t *testing.T) {
	t.Parallel()

	name, err := dataSourceName("mysql://authenticator@127.0.0.1:3306/?parseTime=false")
	if err != nil {
		t.Fatalf("dataSourceName: %v", err)
	}
	if want := "authenticator:@tcp(127.0.0.1:3306)/?parseTime=false"; name != want {
		t.Fatalf("name = %q, want %q", name, want)
	}
}

func TestDataSourceNameRefusesAURIThatIsNotMySQL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		uri  string
	}{
		{name: "another scheme", uri: "postgres://authenticator@127.0.0.1:5432/"},
		{name: "no user at all", uri: "mysql://127.0.0.1:3306/"},
		{name: "an empty user", uri: "mysql://:secret@127.0.0.1:3306/"},
		{name: "no host", uri: "mysql://authenticator@/"},
		{name: "not a URI at all", uri: "mysql://authenticator@127.0.0.1:3306/%zz"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()

			_, err := dataSourceName(one.uri)
			if err == nil {
				t.Fatalf("dataSourceName accepted %q", one.uri)
			}
			// The operator must read which knob holds the bad value.
			if !strings.Contains(err.Error(), "db-uri") {
				t.Fatalf("error %q does not name the db-uri knob", err)
			}
		})
	}
}

func TestDataSourceNameErrorsDoNotRevealSecrets(t *testing.T) {
	t.Parallel()

	for _, uri := range []string{
		"mysql://authenticator:database-password@db.example/%zz",
		"mysql://authenticator:database-password@db.example/?tls=false",
		"mysql://authenticator:database-password@db.example/?parameter=a;b",
	} {
		_, err := dataSourceName(uri)
		if err == nil {
			t.Fatalf("dataSourceName accepted %q", uri)
		}
		if strings.Contains(err.Error(), "database-password") {
			t.Fatalf("error discloses a database password: %v", err)
		}
	}
}
