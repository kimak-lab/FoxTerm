# Build this from the folder above: docker build -f server/Dockerfile -t foxterm-server .
# Go builds for the other platform by itself, which is much faster than to emulate that one.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY protocol ./protocol
COPY server/go.mod server/go.sum ./server/
WORKDIR /src/server
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server ./
ARG VERSION=dev TARGETOS TARGETARCH
ENV GOOS=$TARGETOS GOARCH=$TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -ldflags="-w -s -X main.version=$VERSION" -o /out/foxterm-server ./cmd/foxterm-server \
 && GOOS= GOARCH= go run ./internal/notices > /out/THIRD_PARTY_NOTICES \
 && cp LICENSE /out/LICENSE && mkdir -p /out/keys /out/tls /out/run

# There is nothing else in it: no shell, and no other programs.
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/foxterm-server /out/LICENSE /out/THIRD_PARTY_NOTICES /
# New volumes take the owner of these folders.
COPY --from=build --chown=65532:65532 /out/keys /var/lib/foxterm/keys
COPY --from=build --chown=65532:65532 /out/tls /var/lib/foxterm/tls
COPY --from=build --chown=65532:65532 /out/run /run/foxterm
COPY --from=build --chown=65532:65532 /out/run /run/foxterm-relay
USER 65532:65532
LABEL org.opencontainers.image.source="https://github.com/kimak-lab/FoxTerm" org.opencontainers.image.licenses="AGPL-3.0-only"
ENTRYPOINT ["/foxterm-server"]
