# api-server-go

The release registry API in Go, using only the standard library. It replaces
the Flask server in [`../api-server`](../api-server) and answers every request
the same way. It is built to run on Cloud Run.

## Run

```sh
make run        # serves the checkout above on :8000
```

Configuration is all environment variables:

| Variable | Default | |
|---|---|---|
| `PORT` | `8000` | Cloud Run sets this. 8000 was granian's default. |
| `HOST` | `0.0.0.0` | |
| `REGISTRY_ROOT` | `.` | Checkout of this repository to serve |
| `SENTRY_DSN`, `SENTRY_ENVIRONMENT`, `SENTRY_RELEASE` | | Error reporting. Without a DSN, errors are only logged. |
| `DD_AGENT_HOST`, `DD_DOGSTATSD_PORT`, `DATADOG_TAGS`, `DD_ENV`, `DD_SERVICE`, `DD_VERSION`, `METRICS_PREFIX` | `localhost`, `8125`, … | DogStatsD counters, as before. `DD_DOGSTATSD_DISABLE=1` turns them off. |

`go run . -check` loads the registry and exits. The image build runs it as a
smoke test.

The image is built from the repository root:

```sh
docker build -f api-server-go/Dockerfile .
```

## Layout

- `main.go`: configuration, the HTTP server, graceful shutdown on SIGTERM
- `internal/registry`: reads packages, SDKs, apps, marketing slugs and AWS
  Lambda layers from the checkout
- `internal/server`: routes and handlers
- `internal/semver`: version parsing and ordering
- `internal/telemetry`: a DogStatsD client and a minimal Sentry client
- `internal/parity`, `cmd/paritycheck`: compare two running servers
- `e2e`: black-box tests over HTTP

## Tests

The tests are end-to-end: they start the server and talk HTTP to it.

```sh
make test
```

- `e2e/fixture_test.go` runs about 80 requests against a small registry in
  `e2e/testdata/registry`. That registry is built to hit the edge cases:
  namespaces, `:` in canonical names, prerelease ordering, broken SDK links,
  every kind of marketing slug, download aliases, digests, layer files, bad
  paths, methods and redirects. Each response must match its golden file in
  `e2e/testdata/golden`. The golden files were **recorded from the Python
  server**.
- `e2e/live_test.go` runs against this repository's data: the old pytest
  suite plus data checks, such as every SDK resolving.

The same suite runs against other servers:

```sh
make test-python PYTHON=/path/to/venv/bin/python    # the Python server
E2E_BASE_URL=https://<host> go test ./e2e   # a deployment; the fixture tests skip
```

`make update-golden PYTHON=...` re-records the golden files from the Python
server.

### Parity with the Python server

`cmd/paritycheck` sends the same requests to two servers and reports every
response that differs. It builds about 160,000 requests from the data:

- every version of every package, SDK, app and layer
- download redirects for every file of every app version, in several spellings
- routing, method, encoding and error cases

```sh
# Python on :8000, Go on :8001, both serving the checkout
make parity
```

It compares status codes, the JSON bodies as JSON values, the other bodies
byte for byte, and the headers clients see: `Content-Type`, `Location`,
`Digest`, `Allow` and the CORS headers. CI runs it on every change (see
`.github/workflows/api-server-go.yml`).

## Differences from the Python server

These are deliberate:

- **No response cache.** The Python server cached responses in memory and
  added `X-From-Cache` and `ETag` headers. Its `cache_hit`, `cache_miss` and
  `cache_set` metrics are gone too. The Go server reads the needed file on
  each request. It builds the listings (`/sdks`, `/packages`, `/apps`) once,
  and the AWS Lambda layer responses at start-up, as before. Flask never
  answered `If-None-Match` with a 304, so the `ETag` header never saved a
  client a download.
- **JSON formatting.** Keys are in file order inside package data, and
  non-ASCII text is not escaped. The JSON values are the same.
- **Downloads from app versions without files** return 404. Python crashed
  with a 500.
- **Repeated-slash redirects** use `https` when the request arrived as HTTPS
  (`X-Forwarded-Proto`). Python always redirected to `http`.
- **Lowercase or unknown HTTP methods** get 405. Python accepted `get` and
  answered with an empty body.
- **Malformed percent-escapes** in the path, such as `%zz`, get a 400 from
  Go's HTTP server. Python answered 404.
- **Sentry**: errors and their stack traces are reported. Tracing and
  profiling are not: the Python server sampled every transaction, but that
  needs the SDK.
