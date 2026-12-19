Only reply in ASD-STE100 Simplified Technical English.

For mutation tests, set `GOMAXPROCS=1` and pass `--workers=1` to `mutago` to keep the host responsive.

## Agent skills

### Issue tracker

Issues live in GitHub Issues for `jonbaldie/myrest` (via `gh`). See `docs/agents/issue-tracker.md`.

### Triage labels

Default triage labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout (`GLOSSARY.md` + `docs/adr/` at repo root). See `docs/agents/domain.md`.

## Development environment

Run `make dev-test` on a host with Docker. See [Development](README.md#development)
for the shell commands.

Inside the development image, run `make build test`. The entrypoint starts
MySQL 8 on loopback. If the sandbox replaces the entrypoint, run `myrest-dev`
once before the tests. The image includes `messgo` and `mutago` on `PATH`.

The tests reset the shared fixture databases. Run one test command at a time.
On the host, set `MYREST_MYSQL_HARNESS_PORT` to select a dedicated test server.
Otherwise, the harness tries Docker first and then `127.0.0.1:3306` if Docker fails.

### Run the service end to end

Run `make build`, then run `make mysql-fixtures &`. Wait for `MySQL 8 ready`.
Set `PORT` to the port in the printed DSN. In the image, use `PORT=3306`.
Connect the service as the fixture account `authenticator`.

```bash
printf 'db-uri = "mysql://authenticator:secret@127.0.0.1:%s/"\ndb-schemas = "myrest_fixture"\ndb-anon-role = "myrest_anon"\n' "$PORT" > /tmp/myrest.conf
MYREST_LISTEN=127.0.0.1:3000 ./bin/myrest /tmp/myrest.conf &
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:3000/items
```
