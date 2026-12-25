# syntax=docker/dockerfile:1
# Build: a static binary with everything embedded (templates, assets, SDK, migrations).
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/flyarcade ./cmd/flyarcade \
 && mkdir -p /out/data

# Run: no shell, no package manager, non-root.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/flyarcade /flyarcade
COPY --from=build --chown=65532:65532 /out/data /data
ENV FLYARCADE_DATA_DIR=/data \
    FLYARCADE_BIND=0.0.0.0
VOLUME /data
EXPOSE 8484 8485
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/flyarcade", "-healthcheck"]
ENTRYPOINT ["/flyarcade"]
