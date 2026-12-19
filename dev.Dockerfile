# syntax=docker/dockerfile:1

FROM golang:1.26-bookworm AS tools
RUN go install -ldflags="-s -w" github.com/quality-gates/messgo/cmd/messgo@v0.5.16
RUN CGO_ENABLED=0 go install -ldflags="-s -w" github.com/quality-gates/mutago/v2/cmd/mutago@v2.10.46

FROM ubuntu:24.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    mysql-server-core-8.0 mysql-client-core-8.0 make gcc libc6-dev git curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*

RUN --mount=type=tmpfs,target=/var/lib/mysql \
    useradd --system --user-group mysql \
    && install -d -m 750 -o mysql -g mysql /var/lib/mysql /var/lib/mysql-files /run/mysqld \
    && mysqld --user=mysql --initialize-insecure --skip-log-bin \
    && rm -f /var/lib/mysql/auto.cnf /var/lib/mysql/*.pem \
    && tar -C /var/lib/mysql --sparse -czf /usr/local/share/mysql.tar.gz .

COPY --from=tools /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}"

WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
RUN --mount=type=tmpfs,target=/root/.cache/go-build \
    go build net/http testing github.com/go-sql-driver/mysql github.com/golang-jwt/jwt/v5 \
    && tar -C /root -czf /usr/local/share/go-build.tar.gz .cache/go-build

COPY --from=tools /go/bin/ /usr/local/bin/
COPY <<'SQL' /etc/myrest-init.sql
ALTER USER 'root'@'localhost' IDENTIFIED BY 'myrest';
CREATE USER IF NOT EXISTS 'myrest'@'%' IDENTIFIED BY 'myrest';
SQL

ENV MYREST_MYSQL_HARNESS_PORT=3306 GOFLAGS=-p=1
COPY --chmod=755 <<'SH' /usr/local/bin/myrest-dev
#!/bin/sh
set -eu
if [ -f /usr/local/share/go-build.tar.gz ]; then
    tar -C /root -mxzf /usr/local/share/go-build.tar.gz
    rm /usr/local/share/go-build.tar.gz
fi
log=/run/mysqld/mysql.log
trap 'if [ "$?" -ne 0 ] && [ -f "$log" ]; then tail "$log" >&2; fi' EXIT
if [ ! -d /var/lib/mysql/mysql ]; then
    mkdir -p /var/lib/mysql.new
    tar -C /var/lib/mysql.new -xzf /usr/local/share/mysql.tar.gz
    mv -T /var/lib/mysql.new /var/lib/mysql
fi
if ! mysqladmin --silent ping; then
    mysqld --user=mysql --daemonize --bind-address=127.0.0.1 --mysqlx=OFF \
        --innodb-flush-log-at-trx-commit=2 --sync-binlog=0 \
        --init-file=/etc/myrest-init.sql --log-error="$log"
fi
for account in root myrest; do
    MYSQL_PWD=myrest mysql -h 127.0.0.1 -u "$account" -e 'SELECT 1' >/dev/null
done
exec "$@"
SH

COPY . .
ENTRYPOINT ["myrest-dev"]
CMD ["bash"]
