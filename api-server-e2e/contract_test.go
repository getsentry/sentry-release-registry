package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"
)

// A request to the API. Its path is sent as written, with its query.
type request struct {
	method, path string
}

func get(path string) request { return request{http.MethodGet, path} }

func (r request) String() string { return r.method + " " + r.path }

// A response holds what clients of the API rely on, which is what two
// implementations have to agree on:
//
//   - the status
//   - the headers in contractHeaders
//   - whether the body is JSON, and then its value
//   - the body of any other 200
//
// The rest is free to differ: other headers, how JSON is formatted, and
// the pages that come with errors and redirects.
type response struct {
	status int
	header http.Header
	isJSON bool
	body   []byte
}

var contractHeaders = []string{
	"Location",
	"Digest",
	"Access-Control-Allow-Origin",
	"Access-Control-Allow-Headers",
	"Access-Control-Allow-Methods",
}

func newResponse(r *http.Response) (*response, error) {
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	resp := &response{status: r.StatusCode, header: http.Header{}}
	for _, name := range contractHeaders {
		if v := r.Header.Get(name); v != "" {
			resp.header.Set(name, v)
		}
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	resp.isJSON = mediaType == "application/json"
	if resp.isJSON || r.StatusCode == http.StatusOK {
		resp.body = body
	}
	return resp, nil
}

var client = &http.Client{
	Timeout:   time.Minute,
	Transport: &http.Transport{MaxIdleConnsPerHost: 64},
	// Follow a server's redirects to itself, which is how it corrects a
	// path, as clients would. Stop at redirects to elsewhere: those are
	// downloads, and where they point is what matters.
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Host != via[0].URL.Host || len(via) > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// fetch sends a request to the server at a base URL.
func fetch(base string, rq request) (*response, error) {
	req, err := http.NewRequest(rq.method, base+rq.path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	return newResponse(resp)
}

// diff describes how got differs from want, or returns "" if it does not.
func diff(want, got *response) string {
	var diffs []string
	if want.status != got.status {
		diffs = append(diffs, fmt.Sprintf("status: want %d, got %d", want.status, got.status))
	}
	for _, name := range contractHeaders {
		if w, g := want.header.Get(name), got.header.Get(name); w != g {
			diffs = append(diffs, fmt.Sprintf("%s: want %q, got %q", name, w, g))
		}
	}
	switch {
	case want.isJSON != got.isJSON:
		diffs = append(diffs, fmt.Sprintf("JSON: want %t, got %t", want.isJSON, got.isJSON))
	case want.isJSON && len(want.body)+len(got.body) > 0: // a HEAD has no body
		w, wErr := decodeJSON(want.body)
		g, gErr := decodeJSON(got.body)
		if wErr != nil || gErr != nil {
			diffs = append(diffs, fmt.Sprintf("invalid JSON: want %v, got %v", wErr, gErr))
		} else if d := diffJSON("$", w, g); d != "" {
			diffs = append(diffs, d)
		}
	case !bytes.Equal(want.body, got.body):
		diffs = append(diffs, fmt.Sprintf("body: want %.200q, got %.200q", want.body, got.body))
	}
	return strings.Join(diffs, "\n")
}

// decodeJSON decodes a JSON document into maps, slices, strings, bools and,
// for numbers, *big.Rat: 1e-7 and 1E-07 are the same number, and large
// integers must not lose digits.
func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one JSON value")
	}
	return exactNumbers(v), nil
}

func exactNumbers(v any) any {
	switch v := v.(type) {
	case json.Number:
		if r, ok := new(big.Rat).SetString(v.String()); ok {
			return r.String()
		}
	case map[string]any:
		for k, e := range v {
			v[k] = exactNumbers(e)
		}
	case []any:
		for i, e := range v {
			v[i] = exactNumbers(e)
		}
	}
	return v
}

// diffJSON names the first place where two decoded JSON values differ.
func diffJSON(path string, want, got any) string {
	switch want := want.(type) {
	case map[string]any:
		got, ok := got.(map[string]any)
		if !ok {
			break
		}
		for _, k := range slices.Sorted(keysOf(want, got)) {
			w, inWant := want[k]
			g, inGot := got[k]
			if inWant != inGot {
				return fmt.Sprintf("%s.%s: in want %t, in got %t", path, k, inWant, inGot)
			}
			if d := diffJSON(path+"."+k, w, g); d != "" {
				return d
			}
		}
		return ""
	case []any:
		got, ok := got.([]any)
		if !ok || len(want) != len(got) {
			break
		}
		for i := range want {
			if d := diffJSON(fmt.Sprintf("%s[%d]", path, i), want[i], got[i]); d != "" {
				return d
			}
		}
		return ""
	}
	if reflect.DeepEqual(want, got) {
		return ""
	}
	w, _ := json.Marshal(want)
	g, _ := json.Marshal(got)
	return fmt.Sprintf("%s: want %.200s, got %.200s", path, w, g)
}

func keysOf(maps ...map[string]any) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		seen := map[string]bool{}
		for _, m := range maps {
			for k := range m {
				if !seen[k] {
					seen[k] = true
					if !yield(k) {
						return
					}
				}
			}
		}
	}
}

// A golden file is a response in the format of HTTP itself, so that
// [http.ReadResponse] reads it. It holds only what a response holds, with
// JSON indented for review.
func (r *response) golden() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "HTTP/1.1 %d %s\n", r.status, http.StatusText(r.status))
	if r.isJSON {
		b.WriteString("Content-Type: application/json\n")
	}
	for _, name := range contractHeaders {
		if v := r.header.Get(name); v != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, v)
		}
	}
	b.WriteString("\n")
	if r.isJSON && len(r.body) > 0 {
		json.Indent(&b, bytes.TrimSpace(r.body), "", "  ")
		b.WriteString("\n")
	} else {
		b.Write(r.body)
	}
	return b.Bytes()
}

func parseGolden(data []byte) (*response, error) {
	r, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(data)), nil)
	if err != nil {
		return nil, err
	}
	return newResponse(r)
}
