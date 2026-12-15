PYTHON ?= python3

# Build and run against this checkout.
run:
	REGISTRY_ROOT=.. go run .
.PHONY: run

# All tests, with the e2e suite against the Go server.
test:
	go vet ./...
	go test ./...
.PHONY: test

# The e2e suite against the Python server, to check that the tests describe
# its behaviour. Needs api-server/requirements-base.txt installed.
test-python:
	E2E_PYTHON=$(PYTHON) go test ./e2e -count=1
.PHONY: test-python

# Re-record the golden files from the Python server.
update-golden:
	E2E_PYTHON=$(PYTHON) go test ./e2e -run TestFixtures -update -count=1
.PHONY: update-golden

# Compare every route over all data: the Python server must be listening
# on :8000 and the Go server on :8001, both serving this checkout.
parity:
	go run ./cmd/paritycheck -a localhost:8000 -b localhost:8001 -root ..
.PHONY: parity
