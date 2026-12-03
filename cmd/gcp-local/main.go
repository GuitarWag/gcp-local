package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GuitarWag/gcp-local/internal/auth"
	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/env"
	"github.com/GuitarWag/gcp-local/internal/gateway"
	"github.com/GuitarWag/gcp-local/internal/observability"
	"github.com/GuitarWag/gcp-local/internal/pidfile"
	"github.com/GuitarWag/gcp-local/internal/tlsx"
)

// Build-time identifiers, set via -ldflags by GoReleaser.
// Endpoint schemes used by the CLI's printed URLs and readiness probes.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "start":
		if err := runStart(args); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "env":
		runEnv(args)
	case "gcloud-setup":
		runGcloudSetup(args)
	case "gcloud-teardown":
		runGcloudTeardown(args)
	case "status":
		os.Exit(runStatus())
	case "stop":
		os.Exit(runStop())
	case "reset":
		if err := runReset(args); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "trust":
		if err := runTrust(args); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "version", "-v", "--version":
		fmt.Printf("gcp-local %s (%s, built %s)\n", version, commit, date)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", cmd)
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `gcp-local — local GCP emulator

Usage:
  gcp-local start [--port=N] [--config=FILE] [--no-daemon] [--tls] [--exit-with-parent]
  gcp-local env
  gcp-local gcloud-setup [--port=N] [--project=ID] [--config=NAME] [--tls]
  gcp-local gcloud-teardown [--config=NAME] [--delete]
  gcp-local status
  gcp-local stop
  gcp-local reset [--service=NAME]
  gcp-local trust install|uninstall
  gcp-local version

Flags:
  --tls        serve HTTPS using a self-signed cert under ~/.gcp-local/tls/.
               First use generates the cert; reuses it on subsequent runs.
  --exit-with-parent
               with --no-daemon, stop when the process that started
               gcp-local exits. Test harnesses use it.
`)
}

func runStart(args []string) error {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	port := fs.Int("port", 4443, "port to listen on")
	cfgPath := fs.String("config", "", "config file path")
	noDaemon := fs.Bool("no-daemon", false, "run in foreground")
	useTLS := fs.Bool("tls", false, "serve HTTPS using a self-signed cert under ~/.gcp-local/tls/")
	exitWithParent := fs.Bool("exit-with-parent", false, "with --no-daemon, stop when the parent process exits")
	daemonChild := fs.Bool("__daemon-child", false, "internal: running as daemon child")
	_ = daemonChild
	if err := fs.Parse(args); err != nil {
		return err
	}

	if !*noDaemon && !*daemonChild {
		return startDaemon(args, *port, *useTLS)
	}

	cfg, err := loadConfig(*cfgPath, *port)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	if *useTLS {
		paths, err := tlsx.DefaultPaths()
		if err != nil {
			return fmt.Errorf("tls paths: %w", err)
		}
		if err := tlsx.EnsureCert(paths); err != nil {
			return fmt.Errorf("ensure cert: %w", err)
		}
		cfg.TLS.Enabled = true
		cfg.TLS.CertFile = paths.CertFile
		cfg.TLS.KeyFile = paths.KeyFile
	}

	credsScheme := schemeHTTP
	if cfg.TLS.Enabled {
		credsScheme = schemeHTTPS
	}
	tokenURI := fmt.Sprintf("%s://localhost:%d/token", credsScheme, cfg.Port)
	credsPath, err := auth.WriteFakeCreds(cfg.Project, tokenURI)
	if err != nil {
		return fmt.Errorf("write creds: %w", err)
	}

	otelShutdown, err := observability.Init(context.Background(), "gcp-local", version)
	if err != nil {
		return fmt.Errorf("init otel: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = otelShutdown(ctx)
	}()

	gw, err := gateway.New(cfg, gateway.BuildInfo{Version: version, Commit: commit})
	if err != nil {
		return fmt.Errorf("init gateway: %w", err)
	}

	if err := pidfile.Write(pidfile.Info{
		PID:  os.Getpid(),
		Port: cfg.Port,
		Host: fmt.Sprintf("localhost:%d", cfg.Port),
	}); err != nil {
		return fmt.Errorf("pidfile: %w", err)
	}
	defer func() { _ = pidfile.Remove() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		flushCoverage()
		cancel()
	}()
	if *exitWithParent && *noDaemon {
		go watchParent(ctx, cancel)
	}

	scheme := schemeHTTP
	if cfg.TLS.Enabled {
		scheme = schemeHTTPS
	}
	fmt.Fprintf(os.Stderr, "gcp-local listening on %s://localhost:%d (project=%s)\n", scheme, cfg.Port, cfg.Project)
	fmt.Fprintf(os.Stderr, "credentials: %s\n", credsPath)
	return gw.Run(ctx)
}

func startDaemon(args []string, port int, useTLS bool) error {
	// The readiness probe must never answer from a foreign process: a
	// stale daemon on this port serves old code while start reports
	// success, and the freshly spawned child dies unseen on a bind
	// conflict. Fail before spawning when the port is taken.
	if conn, err := net.DialTimeout("tcp", net.JoinHostPort("localhost", strconv.Itoa(port)), 250*time.Millisecond); err == nil {
		_ = conn.Close()
		return fmt.Errorf("port %d already in use; run 'gcp-local stop' or pick another port", port)
	}
	// Spawn ourselves with --__daemon-child marker, detached. Wait for /healthz.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	childArgs := append([]string{"start", "--__daemon-child"}, args...)
	cmd := exec.Command(exe, childArgs...)
	var childStderr bytes.Buffer
	cmd.Stdout = nil
	cmd.Stderr = &childStderr
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spawn daemon: %w", err)
	}
	pid := cmd.Process.Pid
	// Wait() in a goroutine reaps the child and reports an early death,
	// so the probe below can never mistake another process's 200 for
	// this child's readiness.
	childDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(childDone)
	}()
	deadline := time.Now().Add(5 * time.Second)
	scheme := schemeHTTP
	client := http.DefaultClient
	if useTLS {
		scheme = schemeHTTPS
		// Self-signed cert: skip verification for the readiness probe only.
		client = &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}}
	}
	for time.Now().Before(deadline) {
		select {
		case <-childDone:
			return fmt.Errorf("daemon exited before becoming ready: %s", strings.TrimSpace(childStderr.String()))
		default:
		}
		resp, err := client.Get(fmt.Sprintf("%s://localhost:%d/healthz", scheme, port))
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				fmt.Printf("gcp-local started on :%d (pid=%d)\n", port, pid)
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("daemon failed to become ready within 5s: %s", strings.TrimSpace(childStderr.String()))
}

func runEnv(args []string) {
	fs := flag.NewFlagSet("env", flag.ExitOnError)
	port := fs.Int("port", 0, "port the emulator is on (defaults to pidfile)")
	project := fs.String("project", "local-project", "project id")
	_ = fs.Parse(args)

	resolved := *port
	if resolved == 0 {
		if info, err := pidfile.Read(); err == nil {
			resolved = info.Port
		}
	}
	if resolved == 0 {
		resolved = 4443
	}

	host := fmt.Sprintf("localhost:%d", resolved)
	credsPath := auth.FakeCredsPathOrFallback()
	enabled := map[string]bool{
		env.ServiceStorage:   true,
		env.ServicePubSub:    true,
		env.ServiceFirestore: true,
		env.ServiceBigtable:  true,
		env.ServiceSpanner:   true,
	}
	for _, e := range env.Lines(enabled, host, *project, credsPath) {
		fmt.Println(e)
	}
}

// gcloudServices lists the api_endpoint_overrides/* keys that gcloud honours
// for the services gcp-local emulates. Keys match `gcloud config set
// api_endpoint_overrides/<key>` namespacing.
var gcloudServices = []string{
	"storage",
	"pubsub",
	"secretmanager",
	"cloudtasks",
	"cloudscheduler",
	"cloudkms",
	"logging",
	"monitoring",
	"bigquery",
	"firestore",
	"run",
	"cloudfunctions",
	"sqladmin",
}

func runGcloudSetup(args []string) {
	fs := flag.NewFlagSet("gcloud-setup", flag.ExitOnError)
	port := fs.Int("port", 0, "port the emulator is on (defaults to pidfile)")
	project := fs.String("project", "local-project", "project id")
	cfgName := fs.String("config", "gcp-local", "gcloud configuration name")
	useTLS := fs.Bool("tls", false, "use https:// endpoints (when emulator runs with --tls)")
	_ = fs.Parse(args)

	resolved := *port
	if resolved == 0 {
		if info, err := pidfile.Read(); err == nil {
			resolved = info.Port
		}
	}
	if resolved == 0 {
		resolved = 4443
	}

	scheme := schemeHTTP
	if *useTLS {
		scheme = schemeHTTPS
	}
	endpoint := fmt.Sprintf("%s://localhost:%d/", scheme, resolved)

	fmt.Printf("gcloud config configurations create --no-activate %s 2>/dev/null || true\n", *cfgName)
	fmt.Printf("gcloud config configurations activate %s\n", *cfgName)
	fmt.Println("gcloud config set auth/disable_credentials true")
	fmt.Println("gcloud config set account local-dev")
	fmt.Printf("gcloud config set project %s\n", *project)
	for _, svc := range gcloudServices {
		fmt.Printf("gcloud config set api_endpoint_overrides/%s %s\n", svc, endpoint)
	}
}

func runGcloudTeardown(args []string) {
	fs := flag.NewFlagSet("gcloud-teardown", flag.ExitOnError)
	cfgName := fs.String("config", "gcp-local", "gcloud configuration name")
	del := fs.Bool("delete", false, "delete the gcp-local configuration instead of just deactivating it")
	_ = fs.Parse(args)

	fmt.Println("gcloud config configurations activate default")
	if *del {
		fmt.Printf("gcloud config configurations delete %s --quiet\n", *cfgName)
	}
}

func runStatus() int {
	info, err := pidfile.Read()
	if err != nil {
		fmt.Println("status: not running (no pidfile)")
		return 1
	}
	if !pidfile.Alive(info.PID) {
		fmt.Printf("status: stale pidfile (pid=%d not alive)\n", info.PID)
		return 1
	}
	resp, err := http.Get(fmt.Sprintf("http://%s/healthz", info.Host))
	if err != nil {
		fmt.Printf("status: pid=%d alive, healthz unreachable: %v\n", info.PID, err)
		return 2
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("status: pid=%d alive, /healthz=%d\n", info.PID, resp.StatusCode)
		return 2
	}
	var parsed map[string]any
	_ = json.Unmarshal(body, &parsed)
	fmt.Printf("status: ok %s\n", pidfile.String(*info))
	if svcs, ok := parsed["services"].(map[string]any); ok {
		for k, v := range svcs {
			fmt.Printf("  %s: %v\n", k, v)
		}
	}
	return 0
}

func runStop() int {
	info, err := pidfile.Read()
	if err != nil {
		fmt.Println("stop: not running (no pidfile)")
		return 1
	}
	if !pidfile.Alive(info.PID) {
		_ = pidfile.Remove()
		fmt.Println("stop: stale pidfile removed")
		return 0
	}
	if err := pidfile.SignalTerm(info.PID); err != nil {
		fmt.Printf("stop: signal failed: %v\n", err)
		return 1
	}
	for i := 0; i < 50; i++ {
		if !pidfile.Alive(info.PID) {
			_ = pidfile.Remove()
			fmt.Printf("stop: pid=%d terminated\n", info.PID)
			return 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Printf("stop: pid=%d still alive after 5s\n", info.PID)
	return 1
}

func runReset(args []string) error {
	fs := flag.NewFlagSet("reset", flag.ExitOnError)
	_ = fs.String("service", "", "limit reset to one service (currently ignored)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	info, err := pidfile.Read()
	if err != nil {
		return fmt.Errorf("not running (no pidfile)")
	}
	url := fmt.Sprintf("http://%s/admin/reset", info.Host)
	req, _ := http.NewRequest(http.MethodPost, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("reset failed: %d %s", resp.StatusCode, body)
	}
	fmt.Println("reset: ok")
	return nil
}

func loadConfig(path string, portOverride int) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if portOverride != 0 {
		cfg.Port = portOverride
	}
	return cfg, nil
}

func runTrust(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: gcp-local trust install|uninstall")
	}
	paths, err := tlsx.DefaultPaths()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		return tlsx.TrustInstall(paths, os.Stdout)
	case "uninstall":
		return tlsx.TrustUninstall(paths, os.Stdout)
	default:
		return fmt.Errorf("unknown trust subcommand: %s (expected install|uninstall)", args[0])
	}
}
