FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/shipbeta ./cmd/server \
 && mkdir -p /out/data /out/tmp

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/shipbeta /shipbeta
COPY --from=build /src/LICENSE /LICENSE
COPY --from=build --chown=nonroot:nonroot /out/data /data
COPY --from=build --chown=nonroot:nonroot /out/tmp /tmp
ENV SHIPBETA_STORAGE_PATH=/data
VOLUME /data
EXPOSE 8090
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s CMD ["/shipbeta", "healthcheck"]
ENTRYPOINT ["/shipbeta"]
