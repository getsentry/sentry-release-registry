package parity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// IgnoredHeaders differ by design. The Python server's response cache
// added ETag and X-From-Cache; Date and Server vary anyway. Content-Length
// is compared through the body.
var IgnoredHeaders = []string{"Date", "Server", "Etag", "X-From-Cache", "Content-Length"}

// Response is what a server answered.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Fetch sends a raw request, so that paths reach the server exactly as
// written, with repeated slashes and percent escapes intact.
func Fetch(addr string, req Request) (*Response, error) {
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))

	host := "registry.test"
	var extra strings.Builder
	for k, v := range req.Header {
		if strings.EqualFold(k, "Host") {
			host = v
			continue
		}
		fmt.Fprintf(&extra, "%s: %s\r\n", k, v)
	}
	if _, err := fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\n%sConnection: close\r\n\r\n",
		req.Method, req.Path, host, extra.String()); err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: strings.ToUpper(req.Method)})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// Diff describes how two responses differ, or is empty if they are the
// same in every way clients can rely on.
func Diff(a, b *Response) string {
	var diffs []string
	if a.Status != b.Status {
		diffs = append(diffs, fmt.Sprintf("status %d != %d", a.Status, b.Status))
	}
	keys := map[string]bool{}
	for k := range a.Header {
		keys[k] = true
	}
	for k := range b.Header {
		keys[k] = true
	}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if slices.Contains(IgnoredHeaders, k) {
			continue
		}
		va, vb := a.Header.Get(k), b.Header.Get(k)
		if k == "Allow" {
			va, vb = sortedList(va), sortedList(vb)
		}
		if va != vb {
			diffs = append(diffs, fmt.Sprintf("header %s: %q != %q", k, va, vb))
		}
	}
	if d := diffBody(a, b); d != "" {
		diffs = append(diffs, d)
	}
	return strings.Join(diffs, "\n")
}

func sortedList(v string) string {
	parts := strings.Split(v, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	slices.Sort(parts)
	return strings.Join(parts, ", ")
}

func diffBody(a, b *Response) string {
	isJSON := strings.HasPrefix(a.Header.Get("Content-Type"), "application/json")
	if isJSON && (len(a.Body) > 0 || len(b.Body) > 0) {
		va, errA := decode(a.Body)
		vb, errB := decode(b.Body)
		if errA != nil || errB != nil {
			return fmt.Sprintf("invalid JSON: %v / %v", errA, errB)
		}
		if d := firstDifference(va, vb, "$"); d != "" {
			return "JSON body differs:\n" + d
		}
		return ""
	}
	if !bytes.Equal(a.Body, b.Body) {
		return fmt.Sprintf("body differs:\n  %q\n  %q", truncate(a.Body), truncate(b.Body))
	}
	return ""
}

func decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data")
	}
	return v, nil
}

// firstDifference names the first place two JSON values differ.
func firstDifference(a, b any, path string) string {
	switch a := a.(type) {
	case map[string]any:
		bm, ok := b.(map[string]any)
		if !ok {
			break
		}
		for _, k := range slices.Sorted(mapKeys(a, bm)) {
			if d := firstDifference(a[k], bm[k], path+"."+k); d != "" {
				return d
			}
		}
		return ""
	case []any:
		bl, ok := b.([]any)
		if !ok || len(a) != len(bl) {
			break
		}
		for i := range a {
			if d := firstDifference(a[i], bl[i], fmt.Sprintf("%s[%d]", path, i)); d != "" {
				return d
			}
		}
		return ""
	}
	if equalScalars(a, b) {
		return ""
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return fmt.Sprintf("  at %s: %s != %s", path, truncate(ja), truncate(jb))
}

// equalScalars compares JSON scalars; numbers by value, so 1e-07 equals 1e-7.
func equalScalars(a, b any) bool {
	na, okA := a.(json.Number)
	nb, okB := b.(json.Number)
	if okA && okB {
		ra, okA := new(big.Rat).SetString(string(na))
		rb, okB := new(big.Rat).SetString(string(nb))
		return okA && okB && ra.Cmp(rb) == 0
	}
	return reflect.DeepEqual(a, b)
}

func mapKeys(a, b map[string]any) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range a {
			if !yield(k) {
				return
			}
		}
		for k := range b {
			if _, ok := a[k]; !ok && !yield(k) {
				return
			}
		}
	}
}

func truncate(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

// KnownDifference returns why a and b may differ for req, or "" if they
// must not. These are deliberate changes from the Python server, which is
// always a.
func KnownDifference(req Request, a, b *Response) string {
	// Python failed with a KeyError when asked to download from an app
	// version that lists no files; the Go server answers 404 as it does for
	// any other missing download.
	if a.Status == http.StatusInternalServerError && b.Status == http.StatusNotFound &&
		strings.Contains(req.Path, "response=download") {
		return "download from an app version without files: 404, not 500"
	}
	return ""
}

// Result is the outcome of one request.
type Result struct {
	Request Request
	Diff    string // empty if the responses match
	Known   string // why the difference is expected, if it is
	Err     error
}

// Run sends every request to both servers with the given concurrency and
// returns the results in request order.
func Run(addrA, addrB string, reqs []Request, concurrency int) []Result {
	results := make([]Result, len(reqs))
	work := make(chan int)
	var wg sync.WaitGroup
	for range max(concurrency, 1) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				req := reqs[i]
				results[i].Request = req
				a, err := Fetch(addrA, req)
				if err != nil {
					// The Python server now and then answers with a stray
					// statsd datagram; one retry gets the real response.
					a, err = Fetch(addrA, req)
				}
				if err != nil {
					results[i].Err = fmt.Errorf("%s: %w", addrA, err)
					continue
				}
				b, err := Fetch(addrB, req)
				if err != nil {
					results[i].Err = fmt.Errorf("%s: %w", addrB, err)
					continue
				}
				if results[i].Diff = Diff(a, b); results[i].Diff != "" {
					results[i].Known = KnownDifference(req, a, b)
				}
			}
		}()
	}
	for i := range reqs {
		work <- i
	}
	close(work)
	wg.Wait()
	return results
}
