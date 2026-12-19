# syntax=docker/dockerfile:1

FROM golang:1.26-bookworm AS tools
RUN go install github.com/quality-gates/messgo/cmd/messgo@v0.5.16
RUN CGO_ENABLED=0 go install github.com/quality-gates/mutago/v2/cmd/mutago@v2.10.46

FROM ubuntu:24.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    mysql-server-core-8.0 mysql-client-core-8.0 build-essential git curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=tools /usr/local/go /usr/local/go
COPY --from=tools /go/bin/ /usr/local/bin/
ENV PATH="/usr/local/go/bin:${PATH}"

WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download

RUN useradd --system --user-group mysql \
    && install -d -m 750 -o mysql -g mysql /var/lib/mysql /var/lib/mysql-files /run/mysqld
COPY <<'SQL' /etc/myrest-init.sql
ALTER USER 'root'@'localhost' IDENTIFIED BY 'myrest';
CREATE USER IF NOT EXISTS 'myrest'@'%' IDENTIFIED BY 'myrest';
SQL

ENV MYREST_MYSQL_HARNESS_PORT=3306 GOFLAGS=-p=1
COPY --chmod=755 <<'SH' /usr/local/bin/myrest-dev
#!/bin/sh
set -eu
if [ ! -d /var/lib/mysql/mysql ]; then
    mysqld --user=mysql --initialize-insecure
fi
if ! mysqladmin --silent ping; then
    mysqld --user=mysql --daemonize --bind-address=127.0.0.1 --mysqlx=OFF \
        --init-file=/etc/myrest-init.sql
fi
exec "$@"
SH

COPY . .
ENTRYPOINT ["myrest-dev"]
CMD ["bash"]
