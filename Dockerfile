# syntax=docker/dockerfile:1

ARG GO_VERSION=1.22
ARG ALPINE_VERSION=3.20

FROM golang:${GO_VERSION}-alpine AS source

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

FROM source AS test
RUN go test ./...

FROM test AS build

ARG TARGETOS
ARG TARGETARCH

RUN CGO_ENABLED=0 \
    GOOS=${TARGETOS} \
    GOARCH=${TARGETARCH} \
    go build \
      -trimpath \
      -ldflags="-s -w" \
      -o /out/order-service \
      ./cmd/api

FROM golang:${GO_VERSION}-alpine AS goose-build

ARG GOOSE_VERSION=v3.20.0

RUN CGO_ENABLED=0 \
    GOBIN=/out \
    go install github.com/pressly/goose/v3/cmd/goose@${GOOSE_VERSION}

FROM alpine:${ALPINE_VERSION} AS migration

RUN addgroup -S app \
    && adduser -S -G app -u 10001 app \
    && apk add --no-cache ca-certificates tzdata

COPY --from=goose-build /out/goose /usr/local/bin/goose
COPY --chown=app:app migrations /migrations

USER app

ENTRYPOINT ["goose"]

FROM alpine:${ALPINE_VERSION} AS runtime

RUN addgroup -S app \
    && adduser -S -G app -u 10001 app \
    && apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY --from=build --chown=app:app /out/order-service /app/order-service

USER app

EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/health >/dev/null || exit 1

ENTRYPOINT ["/app/order-service"]