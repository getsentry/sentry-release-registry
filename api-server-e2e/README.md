# api-server-e2e

End-to-end tests for the release registry API. They start a server and talk
to it over HTTP, and share no code with it: this is a Go module of its own,
with nothing but tests.

```sh
go test ./...
```

builds the Go server in [`../api-server-go`](../api-server-go), starts it,
and runs:

| | |
|---|---|
| `TestFixtures` | About 100 requests to a server for `testdata/registry`, a small registry with every kind of entry and the odd cases among them. Each response has to match its file in `testdata/golden`, which was recorded **from the Python server**. |
| `TestLive` | Requests to a server for this repository, so they test the data too: every SDK resolves, downloads redirect to the right files, and so on. |
| `TestDifferences` | The few requests that the Go server answers differently on purpose. |
| `TestMetrics`, `TestSentry` | What the Go server sends to DogStatsD and to Sentry, received by stand-ins. |

What has to match is in `contract_test.go`: the status, the `Location`,
`Digest` and CORS headers, the JSON as a value, and other bodies of a 200.

## With the Python server

Point `E2E_PYTHON` at a Python that has
`../api-server/requirements-base.txt` installed:

```sh
E2E_PYTHON=/path/to/venv/bin/python go test -timeout 30m ./...
```

Then the tests above run for the Python server too, which shows that they
describe what it does. And `TestParity` runs: it sends about 160,000
requests to both servers, both serving this repository, and fails for any
response that differs. The requests cover every version of every package,
SDK, app and AWS Lambda layer, every download, and odd and wrong requests.

CI does both on every change. When the Python server is gone, so can
`TestParity` and `E2E_PYTHON`; the golden files stay.

`go test -run TestFixtures -update` records the golden files again, from the
Python server.

## Against a deployment

```sh
E2E_BASE_URL=https://release-registry.example.com go test -run TestLive
```

runs `TestLive` against a server that is already running.
