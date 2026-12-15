// Package e2e tests the API server as a black box over HTTP.
//
// By default the tests build and start the Go server. Environment variables
// point them elsewhere:
//
//	E2E_PYTHON=/path/to/python  start the Python server (api-server/) under
//	                            granian instead; the interpreter needs its
//	                            requirements installed
//	E2E_BASE_URL=https://...    test a running server, such as a deployment;
//	                            only the tests on the repository's data run
//
// Run with -update against the Python server to record the golden files in
// testdata/golden from the reference implementation:
//
//	E2E_PYTHON=.venv/bin/python go test ./e2e -update
package e2e

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files from the server's responses")

var (
	// liveURL serves this repository's data.
	liveURL string
	// fixtureAddr serves testdata/registry, or is empty with E2E_BASE_URL.
	fixtureAddr string
)

func TestMain(m *testing.M) {
	flag.Parse()
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	if base := os.Getenv("E2E_BASE_URL"); base != "" {
		liveURL = strings.TrimSuffix(base, "/")
		return m.Run(), nil
	}

	repo, err := filepath.Abs("../..")
	if err != nil {
		return 0, err
	}
	fixture, err := filepath.Abs("testdata/registry")
	if err != nil {
		return 0, err
	}
	tmp, err := os.MkdirTemp("", "e2e")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)

	start := startGo
	if py := os.Getenv("E2E_PYTHON"); py != "" {
		start = func(tmp, root string) (*exec.Cmd, string, error) { return startPython(py, tmp, repo, root) }
	} else if err := buildGo(tmp); err != nil {
		return 0, err
	}

	var liveAddr string
	for _, s := range []struct {
		root string
		addr *string
	}{{repo, &liveAddr}, {fixture, &fixtureAddr}} {
		cmd, addr, err := start(tmp, s.root)
		if err != nil {
			return 0, err
		}
		defer func() {
			// Kill the process group: granian runs its workers as children.
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}()
		if err := waitHealthy(addr); err != nil {
			return 0, err
		}
		*s.addr = addr
	}
	liveURL = "http://" + liveAddr
	return m.Run(), nil
}

func buildGo(tmp string) error {
	cmd := exec.Command("go", "build", "-o", filepath.Join(tmp, "api-server"), "..")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func startGo(tmp, root string) (*exec.Cmd, string, error) {
	addr, err := freeAddr()
	if err != nil {
		return nil, "", err
	}
	_, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(filepath.Join(tmp, "api-server"))
	cmd.Env = append(os.Environ(), "HOST=127.0.0.1", "PORT="+port, "REGISTRY_ROOT="+root, "DD_DOGSTATSD_DISABLE=1", "SENTRY_DSN=")
	return cmd, addr, startInGroup(cmd)
}

func startInGroup(cmd *exec.Cmd) error {
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd.Start()
}

// startPython runs api-server/apiserver.py as production did. The Python
// server serves the folder above its own, so for a fixture it runs from a
// folder that links to both.
func startPython(python, tmp, repo, root string) (*exec.Cmd, string, error) {
	addr, err := freeAddr()
	if err != nil {
		return nil, "", err
	}
	if root != repo {
		dir, err := os.MkdirTemp(tmp, "python-root")
		if err != nil {
			return nil, "", err
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, "", err
		}
		for _, e := range entries {
			if err := os.Symlink(filepath.Join(root, e.Name()), filepath.Join(dir, e.Name())); err != nil {
				return nil, "", err
			}
		}
		if err := os.Mkdir(filepath.Join(dir, "api-server"), 0o755); err != nil {
			return nil, "", err
		}
		src := filepath.Join(repo, "api-server", "apiserver.py")
		if err := os.Symlink(src, filepath.Join(dir, "api-server", "apiserver.py")); err != nil {
			return nil, "", err
		}
		root = dir
	}
	host, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(python, "-m", "granian", "--interface", "wsgi", "--host", host, "--port", port, "apiserver:app")
	cmd.Dir = filepath.Join(root, "api-server")
	cmd.Env = append(os.Environ(), "PYTHONPATH="+cmd.Dir, "FLASK_ENV=production", "SENTRY_DSN=")
	return cmd, addr, startInGroup(cmd)
}

func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

func waitHealthy(addr string) error {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("server on %s did not become healthy", addr)
}
