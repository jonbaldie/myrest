# Authentication

myrest authenticates clients with a Bearer JWT and authorizes them with MySQL
grants of the active **database role**. There is no second application ACL.

## Bearer JWT

Send `Authorization: Bearer <jwt>` (the word `Bearer` may be lower case). myrest
verifies:

- the signature against `jwt-secret` (with `jwt-secret-is-base64` when set)
- the time claims `exp`, `nbf`, and `iat`, with a 30-second clock skew
- the audience claim against `jwt-aud` when that knob is set. **JWT audience
  enforcement** rejects a missing, null, or empty `aud` claim, and it rejects a
  claim that does not contain the exact configured audience.

The claim named by `jwt-role-claim-key` (default `.role`) names the **database
role**. myrest activates that role on a pooled **authenticator** connection for
the request. `jwt-cache-max-entries` bounds the token cache; `0` turns the cache
off.

When `jwt-aud` is not set, myrest does not apply audience validation. This
preserves the existing permissive behavior for tokens with missing, null, empty,
or unrelated audience claims.

Strict **JWT audience enforcement** is an intentional security exception to
old PostgREST wire parity. It prevents a token issued for another service from
authorizing a myrest request when the operator configures `jwt-aud`.

When there is no usable JWT and `db-anon-role` is set, the request runs as the
**anonymous database role**. When there is no usable JWT and no anonymous role,
myrest answers with `PGRST302`.

| Failure | Code | HTTP status |
| --- | --- | --- |
| Invalid or undecodable JWT, including an empty Bearer token | `PGRST301` | 401 |
| No Bearer JWT and anonymous access disabled | `PGRST302` | 401 |
| JWT claims validation failed (expired, audience, …) | `PGRST303` | 401 |

## Partial match: role identity

After a successful **role switch**, MySQL grants follow the active database
role, but SQL `CURRENT_USER()` stays the **authenticator**. Design policies and
routines on grants and `CURRENT_ROLE()`, not on `CURRENT_USER()` equality with
the JWT role.

## Pre-request hook

When `db-pre-request` names a zero-argument procedure as `database.routine`,
myrest calls it after the **role switch** and before the main statement of the
request. The hook runs as the active **database role** and needs that role's
EXECUTE grant. A failing hook returns the error envelope with `MYREST002`, and
the main statement does not run. On a write or **RPC** request the hook runs
inside the same request transaction as the main work, so `db-tx-end` ends both;
see [Transaction end and isolation](transactions.md). myrest injects no JWT
claims and no headers as session variables for the hook. When `db-pre-request`
is unset, myrest calls nothing.

## Not supported

| Feature | Refusal |
| --- | --- |
| Postgres row-level security | Prefer `row-security` → `MYREST001`. myrest offers no fake RLS. Authorization is only MySQL grants of the active role. |
| Request GUCs / `request.jwt.claims` in SQL | Prefer `jwt-claims` → `MYREST001`. myrest never injects claims or headers into SQL. Claims stay on the HTTP wire. |
| Non-Bearer credential schemes | `Authorization` schemes other than Bearer → `MYREST001`. |

The Prefer names above are myrest refuse probes for Postgres-only authz features that have no PostgREST client opt-in header. Ordinary Prefer values that the read and write tickets own are unchanged.

## Full match rows

| Item | Parity label | Scenarios |
| --- | --- | --- |
| Bearer JWT read and claimed authentication error | full match | auth-001, auth-003 |
| Anonymous database role read | full match | auth-002 |

## Gap list rows

| Item | Parity label | Scenarios |
| --- | --- | --- |
| Role impersonation identity (`CURRENT_USER`) | partial match | auth-004, auth-008 |
| Postgres row-level security | not supported | auth-005 |
| Request GUCs / `request.jwt.claims` in SQL | not supported | auth-006 |
| Non-Bearer credential schemes | not supported | auth-007 |
