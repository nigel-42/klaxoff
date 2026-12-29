# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS src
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
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH:-$(go env GOARCH)} \
    go build -trimpath -ldflags="-s -w" -o /out/klaxoff ./cmd/klaxoff

# Export-only stage: docker build --target build --output type=local,dest=./bin .
FROM scratch AS build
COPY --from=compile /out/klaxoff /klaxoff

FROM debian:bookworm-slim AS runtime-dirs
RUN mkdir -p /data /etc/klaxoff \
    && chown 65532:65532 /data /etc/klaxoff

FROM gcr.io/distroless/static-debian12:nonroot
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
