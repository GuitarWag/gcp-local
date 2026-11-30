package testutil

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type Emulator struct {
	Host   string
	Port   int
	TLS    bool
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Start launches gcp-local on a random free port and waits until it's ready.
// Caller must have built a binary at the path returned by BinaryPath().
func Start(t *testing.T) *Emulator {
	return StartArgs(t)
}

// StartArgs is like Start but threads extra CLI flags (for example "--tls")
// through to the gcp-local binary. The "--port" and "--no-daemon" flags are
// added automatically. If "--tls" appears in extraArgs the readiness probe
// switches to HTTPS with InsecureSkipVerify.
func StartArgs(t *testing.T, extraArgs ...string) *Emulator {
	return StartArgsEnv(t, nil, extraArgs...)
}

// StartArgsEnv is StartArgs plus extra environment variables for the
// child process. extraEnv values follow the "KEY=VALUE" form expected
// by os/exec. Nil or empty means inherit only the parent environment.
func StartArgsEnv(t *testing.T, extraEnv []string, extraArgs ...string) *Emulator {
	t.Helper()
	binPath := BinaryPath(t)
	port := freePort(t)
	ctx, cancel := context.WithCancel(context.Background())

	useTLS := false
	for _, a := range extraArgs {
		if a == "--tls" || strings.HasPrefix(a, "--tls=") {
			useTLS = true
		}
	}

	cmdArgs := append([]string{"start", "--port=" + strconv.Itoa(port), "--no-daemon", "--exit-with-parent"}, extraArgs...)
	cmd := exec.CommandContext(ctx, binPath, cmdArgs...)
	if dir := coverDir(); dir != "" {
		extraEnv = append(extraEnv, "GOCOVERDIR="+dir)
		// SIGKILL loses coverage data; interrupt lets the binary flush it.
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 10 * time.Second
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	// Discard the child's stdio. Inheriting the test runner's stderr keeps
	// the I/O pipes open after the child exits and trips go test's
	// WaitDelay under parallel CI execution.
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("failed to start gcp-local: %v", err)
	}

	host := fmt.Sprintf("localhost:%d", port)
	if err := waitReadyScheme(host, useTLS, 10*time.Second); err != nil {
		_ = cmd.Process.Kill()
		cancel()
		t.Fatalf("gcp-local not ready: %v", err)
	}
	em := &Emulator{Host: host, Port: port, TLS: useTLS, cmd: cmd, cancel: cancel}
	t.Cleanup(em.Stop)
	return em
}

func (e *Emulator) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
	if coverDir() != "" && e.cmd != nil {
		_ = e.cmd.Wait()
		return
	}
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
		_ = e.cmd.Wait()
	}
}

func (e *Emulator) URL(path string) string {
	scheme := "http"
	if e.TLS {
		scheme = "https"
	}
	return scheme + "://" + e.Host + path
}

func waitReady(host string, timeout time.Duration) error {
	return waitReadyScheme(host, false, timeout)
}

func waitReadyScheme(host string, useTLS bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	scheme := "http"
	if useTLS {
		scheme = "https"
		client = &http.Client{
			Timeout: 500 * time.Millisecond,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
			},
		}
	}
	for time.Now().Before(deadline) {
		resp, err := client.Get(scheme + "://" + host + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("gcp-local not ready after %v", timeout)
}

var cachedBinPath string

// coverDir is set by scripts/ci/coverage.sh to collect binary coverage.
func coverDir() string { return os.Getenv("GCP_LOCAL_COVERDIR") }

// BinaryPath returns a path to a freshly built gcp-local binary, cached per test run.
func BinaryPath(t *testing.T) string {
	t.Helper()
	if cachedBinPath != "" {
		return cachedBinPath
	}
	tmpDir, err := os.MkdirTemp("", "gcp-local-bin-")
	if err != nil {
		t.Fatalf("mkdir temp: %v", err)
	}
	binPath := filepath.Join(tmpDir, "gcp-local")
	args := []string{"build", "-o", binPath}
	if coverDir() != "" {
		args = append(args, "-cover", "-coverpkg=./...")
	}
	cmd := exec.Command("go", append(args, "./cmd/gcp-local")...)
	cmd.Dir = repoRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build gcp-local: %v\n%s", err, out)
	}
	cachedBinPath = binPath
	return binPath
}

// RemoveBinary deletes the binary that BinaryPath built.
func RemoveBinary() {
	if cachedBinPath != "" {
		_ = os.RemoveAll(filepath.Dir(cachedBinPath))
	}
}

// repoRoot returns the gcp-local repo root assuming tests live at tests/go.
func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// from tests/go or tests/go/<subdir>, go up to repo root
	dir := wd
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			// check if this go.mod is the root module (has cmd/gcp-local)
			if _, err := os.Stat(filepath.Join(dir, "cmd", "gcp-local")); err == nil {
				return dir
			}
		}
		dir = filepath.Dir(dir)
	}
	t.Fatalf("could not find repo root from %s", wd)
	return ""
}
