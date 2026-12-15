# Build from the root of the repository, which is the data to serve:
#   docker build -f api-server-go/Dockerfile .
FROM golang:1.27 AS build

WORKDIR /src
COPY api-server-go/ .
RUN CGO_ENABLED=0 go build -trimpath -o /api-server .

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /api-server /api-server

# Links, such as sdks/* and latest.json, are copied as links.
WORKDIR /registry
COPY packages packages
COPY sdks sdks
COPY apps apps
COPY aws-lambda-layers aws-lambda-layers
COPY misc misc

# Fail the build if the registry does not load.
RUN ["/api-server", "-check"]

# Cloud Run sets PORT. This is the default.
EXPOSE 8000
ENTRYPOINT ["/api-server"]
