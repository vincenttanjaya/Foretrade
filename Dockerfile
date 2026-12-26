# syntax=docker/dockerfile:1
# One image: the Go API serving both SPAs. PORT 8080 is the web app and its
# API; ADMIN_PORT 8081 the admin console (publish it on 127.0.0.1 only).
# Build stages run on the build host's platform and cross-compile, so a
# multi-arch build needs no emulation.

FROM --platform=$BUILDPLATFORM node:24.22.2-alpine AS spa
WORKDIR /src
COPY web/package.json web/package-lock.json web/
COPY admin/package.json admin/package-lock.json admin/
RUN --mount=type=cache,target=/root/.npm npm ci --prefix web --no-audit --no-fund && npm ci --prefix admin --no-audit --no-fund
COPY web web
COPY admin admin
# The console's "open the app" link is baked in at build time.
ARG APP_URL=http://localhost:8080
RUN cd web && VITE_API_URL=/ npm run build
RUN cd admin && VITE_API_URL=/ VITE_APP_URL="$APP_URL" npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS api
WORKDIR /src
COPY api/go.mod api/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY api .
ARG TARGETOS TARGETARCH COMMIT
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -ldflags "-s -w -X main.commit=$COMMIT" -o /out/api ./cmd/api

FROM gcr.io/distroless/static-debian13:nonroot AS app
LABEL org.opencontainers.image.source=https://github.com/vincenttanjaya/Foretrade \
      org.opencontainers.image.description="Self-hosted AI paper-trading desk" \
      org.opencontainers.image.licenses=MIT
COPY --from=api /out/api /api
COPY --from=spa /src/web/dist /web
COPY --from=spa /src/admin/dist /admin
ENV PORT=8080 ADMIN_PORT=8081 WEB_DIR=/web ADMIN_DIR=/admin
EXPOSE 8080 8081
HEALTHCHECK --interval=10s --timeout=5s --start-period=60s --retries=3 CMD ["/api", "healthcheck"]
ENTRYPOINT ["/api"]

# Optional, only built for compose.codex.yaml: the same image plus the Codex CLI, 317 MB of it.
# Before raising the version run the tests in api/internal/llm/codex_real_test.go against it. The
# checksums are the "integrity" of the platform packages on npm, in hex.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS codex-cli
ARG TARGETARCH CODEX_VERSION=0.180.0
RUN set -eu; case "$TARGETARCH" in \
      amd64) npm=linux-x64 cpu=x86_64 sum=27834356eb39a264c22bea2737e6bc28551c5e63f675d737141fc53e292b1907c8539789c8c67fe60bb96efa78f7ef696dbbf1d98c0ee950ccaa64fe6ab73242 ;; \
      arm64) npm=linux-arm64 cpu=aarch64 sum=f1b881aa3e572eb8df0753ca079fd69598ca506850f24a110558b908847083ded95e571dd37f6f8b327780e7ebff7cffd2c51a23ef51c7c19512d4be7ec439b0 ;; \
      *) echo "Codex has no build for $TARGETARCH" >&2; exit 1 ;; esac; \
    wget -qO /codex.tgz "https://registry.npmjs.org/@openai/codex/-/codex-$CODEX_VERSION-$npm.tgz"; \
    echo "$sum  /codex.tgz" | sha512sum -c -; \
    tar -xzf /codex.tgz -C / "package/vendor/$cpu-unknown-linux-musl/bin/codex"; \
    mv "/package/vendor/$cpu-unknown-linux-musl/bin/codex" /usr/local/bin/codex

FROM app AS codex
COPY --from=codex-cli /usr/local/bin/codex /usr/local/bin/codex
ENV CODEX_BIN=/usr/local/bin/codex CODEX_HOME=/codex
# Made here so that the volume mounted on it starts out writable by the app's user.
WORKDIR /codex

# The default image comes last: a plain build has no Codex in it.
FROM app
