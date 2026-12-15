# api-server-go

The release registry API, in Go with only the standard library. It replaces
the Python server in [`../api-server`](../api-server) and is built to run on
Cloud Run.

Its tests are in [`../api-server-e2e`](../api-server-e2e), a module of its
own that talks to the server over HTTP.

## Run

```sh
REGISTRY_ROOT=.. go run .
```

The server is configured through the environment:

| Variable | Default | |
|---|---|---|
| `PORT` | `8000` | Cloud Run sets it. |
| `REGISTRY_ROOT` | `.` | The checkout of this repository to serve. |
| `SENTRY_DSN` | | Where to report errors. `SENTRY_ENVIRONMENT` and `SENTRY_RELEASE` are added to them. |
| `DD_AGENT_HOST`, `DD_DOGSTATSD_PORT` | `localhost`, `8125` | The DogStatsD agent for metrics. `DD_DOGSTATSD_DISABLE=1` turns them off. |
| `DATADOG_TAGS`, `DD_ENV`, `DD_SERVICE`, `DD_VERSION`, `DD_ENTITY_ID` | | Tags for every metric. |
| `METRICS_PREFIX` | `release_registry` | |

Logs are JSON on stderr, in the form Cloud Logging reads.

`go run . -check` loads the registry and exits. The image runs it at build
time, so an image with a broken registry is never built:

```sh
docker build -f api-server-go/Dockerfile .    # from the root of the repository
```

## Layout

| | |
|---|---|
| `main.go` | Configuration, logging, start and shutdown. |
| `internal/registry` | Reads packages, SDKs, apps, marketing slugs and AWS Lambda layers from the checkout. |
| `internal/server` | The routes and their handlers. |
| `internal/semver` | Orders versions. |
| `internal/telemetry` | Metrics for DogStatsD, and errors for Sentry. |

How it works, in short:

- A request reads the files it needs. Only the listings (`/sdks`,
  `/packages`, `/apps`) are kept, once built, and the AWS Lambda layers are
  read at start.
- Names from requests become file names. The registry is opened as an
  [`os.Root`](https://pkg.go.dev/os#Root), which keeps them, and links,
  inside the checkout.
- Every error that is logged goes to Sentry too.

## Differences from the Python server

What clients rely on is the same: status codes, the JSON, and the
`Location`, `Digest` and CORS headers. The tests hold the Go server to that,
request by request. These differences are on purpose:

- **No `X-From-Cache` and `ETag` headers.** They came from the Python
  server's response cache, which the Go server does not need. The Python
  server never answered `If-None-Match` with a 304, so `ETag` saved no
  client a download.
- **Two crashes are now a 404**: a download from an app version that lists
  no files, and a marketing slug that is not a definition (`createdAt`).
- **Paths are normalized.** A path with repeated slashes or `.` and `..`
  segments redirects (307) to the one without. The Python server did this
  (308) for repeated slashes only, and not in package names.
- **JSON is formatted differently**: keys are in the order of the files, and
  characters outside ASCII are not escaped. The values are the same.
- **Error and redirect pages** are those of Go's `net/http`: plain text, not
  HTML.
- **Metrics**: `request` is still counted by route, and the route tags now
  read `/sdks/{sdk_id}/{version}`. The `cache_*` counters are gone with the
  cache.
- **Sentry gets errors only**, not traces and profiles, which need its SDK.
