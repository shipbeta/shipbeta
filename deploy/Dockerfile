FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG TARGETOS TARGETARCH VERSION=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X github.com/shipbeta/shipbeta/internal/version.Version=$VERSION" -o /out/shipbeta ./cmd/server \
 && mkdir -p /out/data /out/tmp

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source=https://github.com/shipbeta/shipbeta \
      org.opencontainers.image.description="Self-hosted distribution for iOS and Android test builds" \
      org.opencontainers.image.licenses=AGPL-3.0-only
COPY --from=build /out/shipbeta /shipbeta
COPY --from=build /src/LICENSE /LICENSE
COPY --from=build --chown=nonroot:nonroot /out/data /data
COPY --from=build --chown=nonroot:nonroot /out/tmp /tmp
ENV SHIPBETA_STORAGE_PATH=/data
VOLUME /data
EXPOSE 8090
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s CMD ["/shipbeta", "healthcheck"]
ENTRYPOINT ["/shipbeta"]
