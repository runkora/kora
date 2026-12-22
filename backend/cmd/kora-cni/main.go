// Command kora-cni installs and runs a chained CNI plugin and tests capture
// from a restricted init container. See the chained workload capture ADR.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/ports"
	"github.com/runkora/kora/backend/internal/platform/probes"
)

const (
	plugin = "kora-cni"
	socket = ".kora-cni.sock"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		if os.Getenv("CNI_COMMAND") != "" {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"code": 100, "msg": "capture failed", "details": err.Error()})
		} else {
			_, _ = fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "install":
			var provider providerCheck
			return probes.WithReadiness(ctx, logging.NewLogger(), 5*time.Second, func(ctx context.Context) (time.Time, error) {
				return time.Time{}, provider.ready(ctx)
			}, install)
		case "check":
			return probe(ctx)
		}
	}
	switch os.Getenv("CNI_COMMAND") {
	case "VERSION":
		_, err := io.WriteString(os.Stdout, `{"cniVersion":"1.1.0","supportedVersions":["0.3.1","0.4.0","1.0.0","1.1.0"]}`)
		return err
	case "DEL", "GC", "STATUS":
		// No allocated IP, device or persistent state. Rules die with the netns.
		return nil
	case "ADD", "CHECK":
		return configure(ctx, os.Stdin, os.Stdout)
	default:
		return errors.New("expected install, check or a CNI command")
	}
}

func configure(ctx context.Context, in io.Reader, out io.Writer) error {
	var cfg struct {
		Prev json.RawMessage `json:"prevResult"`
	}
	if err := json.NewDecoder(in).Decode(&cfg); err != nil {
		return fmt.Errorf("read network config: %w", err)
	}
	if len(cfg.Prev) == 0 || cfg.Prev[0] != '{' {
		return errors.New("capture must follow the primary CNI")
	}
	check := os.Getenv("CNI_COMMAND") == "CHECK"
	target, err := lookup(ctx, os.Getenv("CNI_ARGS"))
	if err != nil {
		return err
	}
	if target.Mode != "" {
		if err = apply(ctx, os.Getenv("CNI_NETNS"), target, check); err != nil {
			return err
		}
	}
	if !check {
		_, err = out.Write(cfg.Prev)
	}
	return err
}

type selection struct {
	Mode    string
	DNS     string
	MCP     string
	Sandbox bool
}

func lookup(ctx context.Context, args string) (selection, error) {
	var none selection
	if !strings.Contains(args, "K8S_POD_NAME=") {
		return none, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return none, err
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "unix", filepath.Join(filepath.Dir(exe), socket))
	// Unrelated pods must still start if the installer is unavailable. Protected
	// pods cannot pass their mandatory init check without the rules below.
	if err != nil {
		return none, nil
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	if err = json.NewEncoder(c).Encode(args); err != nil {
		return none, nil
	}
	var response selection
	if err = json.NewDecoder(c).Decode(&response); err != nil {
		return none, nil
	}
	return response, nil
}

// Only a captured connection to the other loopback address can reach this
// temporary listener. No probe packet can leave the pod during startup.
func probe(ctx context.Context) error {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(ports.CaptureHTTP))
	if err != nil {
		return fmt.Errorf("bind capture check: %w", err)
	}
	defer l.Close()
	go func() {
		c, e := l.Accept()
		if e == nil {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(time.Second))
			_, _ = io.WriteString(c, "captured")
		}
	}()
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "tcp4", "127.0.0.2:80")
	if err != nil {
		return fmt.Errorf("missing outbound redirect: %w", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	response, err := io.ReadAll(io.LimitReader(c, 16))
	if err != nil || string(response) != "captured" {
		return errors.New("capture check failed")
	}
	return nil
}
