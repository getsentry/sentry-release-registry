// Command paritycheck sends the same requests to two running API servers and
// reports every response that differs. It checks the Go server against the
// Python server it replaces:
//
//	paritycheck -a localhost:8000 -b localhost:8001 -root ..
//
// The requests cover every route over all data in the checkout at -root,
// plus routing, method, encoding and error cases.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/parity"
)

func main() {
	a := flag.String("a", "localhost:8000", "address of the reference server")
	b := flag.String("b", "localhost:8001", "address of the server under test")
	root := flag.String("root", ".", "checkout of the registry both servers serve")
	concurrency := flag.Int("concurrency", 8, "requests in flight")
	maxReport := flag.Int("max-report", 50, "differences to print")
	flag.Parse()

	reqs := parity.Corpus(*root)
	fmt.Printf("comparing %d requests: %s (reference) vs %s\n", len(reqs), *a, *b)
	start := time.Now()
	results := parity.Run(*a, *b, reqs, *concurrency)

	failed := 0
	known := map[string]int{}
	for _, r := range results {
		if r.Err == nil && r.Diff == "" {
			continue
		}
		if r.Known != "" {
			known[r.Known]++
			continue
		}
		failed++
		if failed > *maxReport {
			continue
		}
		fmt.Printf("\n%s %s", r.Request.Method, r.Request.Path)
		if len(r.Request.Header) > 0 {
			fmt.Printf(" %v", r.Request.Header)
		}
		fmt.Println()
		if r.Err != nil {
			fmt.Printf("  error: %v\n", r.Err)
		} else {
			fmt.Println(r.Diff)
		}
	}
	for reason, n := range known {
		fmt.Printf("\nexpected difference in %d requests: %s\n", n, reason)
	}
	fmt.Printf("\n%d of %d requests differ unexpectedly (%s)\n", failed, len(reqs), time.Since(start).Round(time.Millisecond))
	if failed > 0 {
		os.Exit(1)
	}
}
