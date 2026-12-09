# syntax=docker/dockerfile:1
# PutraTrade API server. The entrypoint is ./cmd (package main in cmd/main.go);
# the app serves on APP_SERVER_ADDRESS (default ":8080").

ARG GO_VERSION=1.27

FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/putratrade ./cmd

FROM alpine:3.20
RUN addgroup -S nonroot && adduser -S -G nonroot nonroot
COPY --from=builder /out/putratrade /putratrade
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/putratrade"]
