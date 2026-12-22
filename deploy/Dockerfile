# syntax=docker/dockerfile:1

FROM golang:alpine AS builder
WORKDIR /src
RUN apk add --no-cache ca-certificates git

ENV GOPROXY=https://proxy.golang.org,direct \
    GOTOOLCHAIN=auto

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bus-tracker-api ./cmd/api

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=builder /out/bus-tracker-api /bus-tracker-api
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/bus-tracker-api"]