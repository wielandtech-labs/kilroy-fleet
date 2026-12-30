# SPDX-License-Identifier: AGPL-3.0-or-later
# The server with the dashboard, for amd64 and arm64. Build it from the root of the repository:
#   docker build --file deploy/Dockerfile --tag kilroy .

# Both builds run on the computer's own processor, and Go compiles for the other one.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# The type check includes a test that reads these.
COPY docs/ /src/docs/
COPY server/internal/verdict/ /src/server/internal/verdict/
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS server
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web /src/server/internal/dashboard/build/dist ./internal/dashboard/build/dist
ARG TARGETOS TARGETARCH
ARG VERSION=0.0.0-dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /kilroy ./cmd/kilroy

# `kilroy backup` and `kilroy restore` run pg_dump and psql, which must not be older than the
# database. So they come from the image that compose.yaml uses for it, with the libraries they need.
FROM postgres:18-alpine3.25 AS postgres
RUN mkdir /client && cd /usr/local/bin && for program in pg_dump psql; do \
		ldd "$program" | awk '$2 == "=>" && $3 !~ /ld-musl/ { print $3 }'; echo "/usr/local/bin/$program"; \
	done | sort -u | xargs tar -c -h | tar -x -C /client

# The same version of Alpine as above.
FROM alpine:3.25
COPY --from=postgres /client/ /
COPY --from=server /kilroy /usr/local/bin/kilroy
# A new volume gets the owner of the folder that it covers.
RUN mkdir -m 700 /photos && chown 10001:10001 /photos && pg_dump --version && psql --version
USER 10001:10001
ENV KILROY_LISTEN_ADDR=:8080
EXPOSE 8080
LABEL org.opencontainers.image.title="Kilroy Fleet" \
	org.opencontainers.image.source="https://github.com/wielandtech-labs/kilroy-fleet" \
	org.opencontainers.image.licenses="AGPL-3.0-or-later"
HEALTHCHECK --interval=10s --timeout=5s --start-period=30s --start-interval=1s \
	CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || exit 1
ENTRYPOINT ["kilroy"]
CMD ["serve"]
