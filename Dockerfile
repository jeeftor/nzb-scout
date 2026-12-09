FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY assets/ /src/assets/
COPY docs/images/ /src/docs/images/
COPY api/openapi.yaml /src/api/openapi.yaml
RUN npm run generate && npm run build

FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/web/dist ./web/dist

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
ARG TARGETOS
ARG TARGETARCH
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags ui -trimpath -ldflags "-s -w \
    -X github.com/jeeftor/nzb-scout/internal/cli.version=${VERSION} \
    -X github.com/jeeftor/nzb-scout/internal/cli.commit=${COMMIT} \
    -X github.com/jeeftor/nzb-scout/internal/cli.buildDate=${BUILD_DATE}" \
    -o /out/nzb-scout .
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} sh scripts/runtime-licenses.sh /out/licenses
# Docker copies these directory permissions into fresh named volumes.
RUN mkdir -p /out/volume-seed/config /out/volume-seed/data \
    && chmod 0700 /out/volume-seed/config /out/volume-seed/data

FROM scratch
ARG VERSION=dev
ARG COMMIT=unknown
LABEL org.opencontainers.image.source="https://github.com/jeeftor/nzb-scout" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.licenses="MIT"

COPY --from=build /out/nzb-scout /nzb-scout
COPY --from=build /out/licenses /licenses
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY LICENSE NOTICE /
COPY --from=build --chown=65532:65532 /out/volume-seed/ /
WORKDIR /data
VOLUME ["/config", "/data"]
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/nzb-scout"]
CMD ["serve"]
HEALTHCHECK --interval=30s --timeout=3s CMD ["/nzb-scout", "healthcheck"]
