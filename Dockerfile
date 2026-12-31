# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS src
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0

FROM src AS test
RUN mkdir -p /tmp/gocache \
    && chown -R 65532:65532 /src /go /tmp
ENV HOME=/tmp GOCACHE=/tmp/gocache
USER 65532:65532
RUN go test ./...

FROM src AS compile
ARG TARGETOS=linux
ARG TARGETARCH
ARG TARGETVARIANT
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
RUN set -eu; \
    arch="${TARGETARCH:-$(go env GOARCH)}"; \
    goarm=""; \
    if [ "$arch" = "arm" ]; then \
      case "${TARGETVARIANT}" in \
        v6) goarm=6 ;; \
        v7|"") goarm=7 ;; \
        *) echo "unsupported ARM variant ${TARGETVARIANT}" >&2; exit 1 ;; \
      esac; \
    fi; \
    GOOS="${TARGETOS}" GOARCH="$arch" GOARM="$goarm" \
    go build -trimpath -ldflags="-s -w -X github.com/nigel-42/klaxoff/internal/version.Version=${VERSION} -X github.com/nigel-42/klaxoff/internal/version.Commit=${COMMIT} -X github.com/nigel-42/klaxoff/internal/version.BuildTime=${BUILD_TIME}" -o /out/klaxoff ./cmd/klaxoff

# Export-only stage: docker build --target build --output type=local,dest=./bin .
FROM scratch AS build
COPY --from=compile /out/klaxoff /klaxoff

FROM --platform=$BUILDPLATFORM debian:trixie-slim AS runtime-dirs
RUN mkdir -p /data /etc/klaxoff \
    && chown 65532:65532 /data /etc/klaxoff

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=runtime-dirs --chown=65532:65532 /data /data
COPY --from=runtime-dirs --chown=65532:65532 /etc/klaxoff /etc/klaxoff
COPY --from=compile /out/klaxoff /klaxoff

ENV KLAXOFF_CONFIG=/etc/klaxoff/klaxoff.yaml \
    KLAXOFF_DATABASE_PATH=/data/klaxoff.db \
    KLAXOFF_API_LISTEN=0.0.0.0:8082

VOLUME /data
EXPOSE 8080 8081 8082
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/klaxoff", "healthcheck"]

ENTRYPOINT ["/klaxoff"]
