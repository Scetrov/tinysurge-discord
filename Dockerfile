# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -mod=readonly -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/tinysurge-discord ./cmd/tinysurge-discord

FROM gcr.io/distroless/static-debian12:nonroot

LABEL org.opencontainers.image.title="tinysurge-discord" \
      org.opencontainers.image.description="Cron-scheduled Miniflux to Discord rich-embed bot with Open Graph and theme-colour scraping" \
      org.opencontainers.image.source="https://github.com/Scetrov/tinysurge-discord" \
      org.opencontainers.image.licenses="Apache-2.0"

COPY --from=build /out/tinysurge-discord /tinysurge-discord

EXPOSE 9102
USER 65532:65532

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/tinysurge-discord", "-healthcheck"]

ENTRYPOINT ["/tinysurge-discord"]
