# syntax=docker/dockerfile:1

ARG GO_VERSION=1.25.4
ARG HUGO_VERSION=0.157.0
ARG BASE_PATH=/ddi-xlsx

FROM golang:${GO_VERSION}-bookworm AS builder
ARG HUGO_VERSION
ARG BASE_PATH
ARG TARGETARCH
WORKDIR /src

# Install Hugo extended matching .github/workflows/docs.yml
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates git && rm -rf /var/lib/apt/lists/* \
 && HUGO_ARCH="${TARGETARCH:-amd64}" \
 && curl -fsSL "https://github.com/gohugoio/hugo/releases/download/v${HUGO_VERSION}/hugo_extended_${HUGO_VERSION}_linux-${HUGO_ARCH}.deb" -o /tmp/hugo.deb \
 && dpkg -i /tmp/hugo.deb \
 && rm -f /tmp/hugo.deb

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# 1. Build server binary (pure Go, no CGo).
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/ddi-xlsx-server ./cmd/ddi-xlsx-server

# 2. Build browser playground WASM and copy matching wasm_exec.js.
RUN GOOS=js GOARCH=wasm go build -trimpath -ldflags='-s -w' -o npm/ddi-xlsx.wasm ./wasm \
 && cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" npm/wasm_exec.js

# 3. Build Hugo site in server mode under BASE_PATH.
RUN cd site \
 && HUGO_ENVIRONMENT=production hugo --config hugo.yaml,hugo.server.yaml --baseURL "${BASE_PATH}/" --gc --minify -d /out/site

FROM debian:bookworm-slim AS runtime
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates libxml2-utils \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -r -u 10001 -m app

WORKDIR /srv
COPY --from=builder /out/ddi-xlsx-server /usr/local/bin/ddi-xlsx-server
COPY --from=builder /out/site /srv/site
RUN mkdir -p /tmp/ddi-xlsx-work && chown -R app:app /srv /tmp/ddi-xlsx-work

USER app
ENV LISTEN_ADDR=:8080 \
    BASE_PATH=/ddi-xlsx \
    SITE_DIR=/srv/site \
    WORK_DIR=/tmp/ddi-xlsx-work

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/ddi-xlsx-server"]
