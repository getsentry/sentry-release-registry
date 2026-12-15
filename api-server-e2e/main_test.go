// Package e2e tests the release registry API from the outside, over HTTP.
// It shares no code with the server. See README.md.
package e2e

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "record testdata/golden from the Python server")

// A target is an implementation of the API to test.
type target struct {
	name string // "go", "python" or "deployment"
	// live is the URL of a server for the data of this repository.
	live string
	// fixture is the URL of a server for testdata/registry. A deployment
	// has none.
	fixture string
}

var (
	targets []target
	// serverBinary is the built Go server, unless a deployment is tested.
	serverBinary string
	// started holds the servers to stop when the tests are done.
	started []*exec.Cmd
	// tmp is for the built server and the logs of the started ones.
	tmp string
)

func TestMain(m *testing.M) {
	flag.Parse()
	code, err := run(m)
	stopServers()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	if url := os.Getenv("E2E_BASE_URL"); url != "" {
		targets = []target{{name: "deployment", live: url}}
		return m.Run(), nil
	}

	repo, err := filepath.Abs("..")
	if err != nil {
		return 0, err
	}
	fixture, err := filepath.Abs("testdata/registry")
	if err != nil {
		return 0, err
	}
	if tmp, err = os.MkdirTemp("", "api-server-e2e"); err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)

	serverBinary = filepath.Join(tmp, "api-server")
	build := exec.Command("go", "build", "-C", filepath.Join(repo, "api-server-go"), "-o", serverBinary, ".")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return 0, fmt.Errorf("building the Go server: %w", err)
	}
	t := target{name: "go"}
	if t.live, err = startGo(repo); err != nil {
		return 0, err
	}
	if t.fixture, err = startGo(fixture); err != nil {
		return 0, err
	}
	targets = append(targets, t)

	if python := os.Getenv("E2E_PYTHON"); python != "" {
		t := target{name: "python"}
		if t.live, err = startPython(python, repo, repo); err != nil {
			return 0, err
		}
		if t.fixture, err = startPython(python, repo, fixture); err != nil {
			return 0, err
		}
		targets = append(targets, t)
	}
	return m.Run(), nil
}

// eachTarget runs a test against every target.
func eachTarget(t *testing.T, test func(t *testing.T, tg target)) {
	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) { test(t, tg) })
	}
}

// targetNamed returns a target, or skips the test if it was not started.
func targetNamed(t *testing.T, name string) target {
	t.Helper()
	for _, tg := range targets {
		if tg.name == name {
			return tg
		}
	}
	if name == "python" {
		t.Skip("needs the Python server: set E2E_PYTHON to a python with api-server/requirements-base.txt installed")
	}
	t.Skipf("needs the %s server", name)
	panic("unreachable")
}

// startGo starts the Go server for the registry at root, with extra
// environment variables, and returns its URL.
func startGo(root string, env ...string) (string, error) {
	port, err := freePort()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(serverBinary)
	cmd.Env = append(os.Environ(), "PORT="+port, "REGISTRY_ROOT="+root, "DD_DOGSTATSD_DISABLE=1", "SENTRY_DSN=")
	cmd.Env = append(cmd.Env, env...)
	return start(cmd, port)
}

// startPython starts the Python server the way its image does, and returns
// its URL. The Python server serves the folder that api-server/ is in, so
// for any other registry it runs from a folder of links.
func startPython(python, repo, root string) (string, error) {
	if root != repo {
		dir, err := os.MkdirTemp(tmp, "python")
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if err := os.Symlink(filepath.Join(root, e.Name()), filepath.Join(dir, e.Name())); err != nil {
				return "", err
			}
		}
		if err := os.Mkdir(filepath.Join(dir, "api-server"), 0o755); err != nil {
			return "", err
		}
		script := filepath.Join("api-server", "apiserver.py")
		if err := os.Symlink(filepath.Join(repo, script), filepath.Join(dir, script)); err != nil {
			return "", err
		}
		root = dir
	}
	port, err := freePort()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(python, "-m", "granian", "--interface", "wsgi",
		"--host", "127.0.0.1", "--port", port, "--workers", "4", "apiserver:app")
	cmd.Dir = filepath.Join(root, "api-server")
	cmd.Env = append(os.Environ(), "PYTHONPATH="+cmd.Dir, "FLASK_ENV=production", "SENTRY_DSN=")
	return start(cmd, port)
}

func freePort() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	_, port, err := net.SplitHostPort(l.Addr().String())
	return port, err
}

// start runs a server and waits until it is healthy. What the server logs
// is shown only if it does not get there: the tests make servers fail on
// purpose, and those errors are not news.
func start(cmd *exec.Cmd, port string) (string, error) {
	logs, err := os.CreateTemp(tmp, "server-*.log")
	if err != nil {
		return "", err
	}
	defer logs.Close()
	cmd.Stdout, cmd.Stderr = logs, logs
	// Its own process group, to stop the workers of granian with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	started = append(started, cmd)

	url := "http://127.0.0.1:" + port
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		resp, err := http.Get(url + "/healthz")
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return url, nil
		}
	}
	output, _ := os.ReadFile(logs.Name())
	return "", fmt.Errorf("%s did not become healthy on %s:\n%s", cmd.Path, url, output)
}

func stopServers() {
	for _, cmd := range started {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	}
}
