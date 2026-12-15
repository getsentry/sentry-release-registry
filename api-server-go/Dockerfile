# Build from the repository root, which holds the data:
#   docker build -f api-server-go/Dockerfile .
FROM golang:1.24 AS builder

WORKDIR /src
COPY api-server-go/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /api-server .

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /api-server /api-server
WORKDIR /work
# Symlinks (sdks/, latest.json, ...) are copied as symlinks.
COPY packages packages
COPY sdks sdks
COPY apps apps
COPY aws-lambda-layers aws-lambda-layers
COPY misc misc

ENV REGISTRY_ROOT=/work

# Smoke test: the data loads.
RUN ["/api-server", "-check"]

# Cloud Run sets PORT; the default matches the Python image's granian.
EXPOSE 8000
ENTRYPOINT ["/api-server"]
