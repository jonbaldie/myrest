# Config surface

myrest keeps a short normative **knob** map with PostgREST kebab-case names.
The **serve gate** requires the **minimum run set** before the process may
listen. Delivery is a config file and/or `MYREST_*` environment variables.
Restart applies config. Live config reload is **not supported**; **schema cache**
reload stays separate.

See [ADR 0007](adr/0007-config-surface-mapping.md) and
[ADR 0009](adr/0009-config-file-format-and-precedence.md).

## File values

Use double quotes for text values, including comma-separated lists and choices:

```text
db-schemas = "myrest_fixture"
db-tx-end = "commit"
db-aggregates-enabled = true
db-max-rows = 500
```

Text without double quotes, including single-quoted text, is refused with the
file line number and knob name. Only boolean and integer knobs accept bare
values. Put comments on separate lines that start with `#`; inline comments are
not supported. A `#` inside double quotes is part of the text.

`MYREST_*` environment values do not need these file quotes.

## Startup checks

After file and environment values are resolved, myrest checks the minimum run
set and local knob shapes before database login or listener creation. It reports
all these faults together, in a fixed order, without secret values:

- `db-pre-request`: empty, or a `database.routine` name. Back quotes in either
  identifier remain valid; the database adapter escapes them.
- `db-anon-role`: a name or `name@host`. Names and explicit hosts must not be
  empty or contain quote, escape, or control characters.
- `jwt-secret`: a nonempty secret must decode as standard base64 when
  `jwt-secret-is-base64` is `true`. Raw secrets and anonymous-only operation
  remain valid.

These checks do not test database connectivity, object existence, or privileges.
A malformed setting that previously failed each request now stops startup.

Startup errors name the line, knob, or environment variable but do not include
raw values. This rule protects database passwords and JWT signing material.

## Network transport

`MYREST_LISTEN` sets the bind address and defaults to `127.0.0.1:3000`.
Loopback listeners may use HTTP.

When `jwt-secret` is set, a non-loopback listener must use native TLS or an
explicit insecure transport opt-in. Set `MYREST_TLS_CERT_FILE` and
`MYREST_TLS_KEY_FILE` to a certificate and private-key pair to use HTTPS
directly. Set `MYREST_ALLOW_INSECURE_HTTP=true` only when a TLS-terminating
proxy reaches myrest over a trusted private network. Do not expose that
plaintext listener to untrusted networks.

An anonymous-only service may bind a non-loopback address over HTTP because it
cannot verify or accept a JWT. A process that later gets `jwt-secret` still
needs TLS or the explicit opt-in.

For MySQL, `db-uri` uses plaintext transport for loopback hosts. For every
non-loopback host, myrest sets `tls=true` by default. An explicit `tls=false`,
`tls=preferred`, or `tls=skip-verify` value is refused. `tls=true` uses
certificate verification against the address in the URI.

## Full match rows

| Item | Parity label | Scenarios | Client-visible error |
| --- | --- | --- | --- |
| Serve gate for an incomplete minimum run set | full match | cfg-001 | yes |
| Config file and MYREST_* environment delivery | full match | cfg-002 | |

## Gap list rows

| Item | Parity label | Scenarios |
| --- | --- | --- |
| Config drop-list knobs (in-database config, NOTIFY channel, search_path extras, GUC hoist, plan-media gate, admin listen) | not supported | cache-004 |
| Live config reload | not supported | cfg-003 |

Drop-list knobs share one refuse path: the process refuses an unknown knob in
the config file. `cache-004` proves that path with `db-channel` (NOTIFY).
