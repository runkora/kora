package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/runkora/kora/backend/internal/platform/atomicfile"
)

const (
	binDir  = "/host/bin"
	confDir = "/host/conf"
)

func install(ctx context.Context) error {
	path, err := conflist()
	if err != nil {
		return fmt.Errorf("locate provider configuration: %w", err)
	}
	dns, err := resolver()
	if err != nil {
		return fmt.Errorf("resolve cluster DNS: %w", err)
	}
	// A lock serializes upgrades. A crash may leave a stale socket inode.
	lock, err := os.Open(binDir)
	if err != nil {
		return fmt.Errorf("open CNI binary directory: %w", err)
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("lock CNI binary directory: %w", err)
	}
	socketPath := filepath.Join(binDir, socket)
	if st, e := os.Lstat(socketPath); e == nil && st.Mode()&os.ModeSocket != 0 {
		if err = os.Remove(socketPath); err != nil {
			return fmt.Errorf("remove stale selector socket: %w", err)
		}
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		return fmt.Errorf("listen on selector socket: %w", err)
	}
	defer listener.Close()
	if err = os.Chmod(socketPath, 0600); err != nil {
		return fmt.Errorf("secure selector socket: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, dns) }()
	binary, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return fmt.Errorf("read installer binary: %w", err)
	}
	if err = atomicfile.Replace(filepath.Join(binDir, plugin), binary, 0755); err != nil {
		return fmt.Errorf("install capture binary: %w", err)
	}
	reg := registration{path: path}
	if err = reg.update(ctx, true); err != nil {
		return fmt.Errorf("register capture plugin: %w", err)
	}
	return reg.watch(ctx, done, binary, filepath.Join(binDir, plugin))
}

// Track the original provider bytes for a lossless rollback when the
// provider has not changed anything else in the meantime.
type registration struct {
	path              string
	before, installed []byte
}

func (r *registration) watch(ctx context.Context, done <-chan error, binary []byte, binaryPath string) (exitErr error) {
	// A stopped selector or missing executable would block all new pods on this node.
	defer func() { exitErr = errors.Join(exitErr, r.update(ctx, false)) }()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var repaired bool
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return err
		case <-tick.C:
			if _, err := os.Stat(binaryPath); errors.Is(err, os.ErrNotExist) {
				if err = atomicfile.Replace(binaryPath, binary, 0755); err != nil {
					return err
				}
			}
			if !repaired && r.restoreProvider(ctx) {
				repaired = true
			}
		}
	}
}

// A provider restart can restore its original list. Repair that specific
// case once. Repeated conflicts or a new provider config fail readiness.
func (r *registration) restoreProvider(ctx context.Context) bool {
	current, err := os.ReadFile(r.path)
	if err != nil || bytes.Equal(current, r.installed) {
		return false
	}
	if !r.matchesProvider(current) || preflight(ctx, current) != nil {
		return false
	}
	info, err := os.Lstat(r.path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if err := replaceProvider(r.path, current, r.installed, info.Mode().Perm()); err != nil {
		return false
	}
	r.before = current
	return true
}

func (r *registration) matchesProvider(current []byte) bool {
	if r.before != nil {
		return bytes.Equal(current, r.before)
	}
	// After an installer restart only the installed bytes are known.
	// Reattaching to the provider's list must reproduce them exactly.
	detached, err := rewrite(current, false)
	if err != nil || !bytes.Equal(current, detached) {
		return false
	}
	restored, err := rewrite(current, true)
	return err == nil && bytes.Equal(restored, r.installed)
}

func resolver() (string, error) {
	dns := os.Getenv("DNS_IP")
	if dns == "" {
		conf, err := os.ReadFile("/etc/resolv.conf")
		if err != nil {
			return "", err
		}
		for line := range strings.SplitSeq(string(conf), "\n") {
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "nameserver" {
				dns = fields[1]
				break
			}
		}
	}
	ip, err := netip.ParseAddr(dns)
	if err != nil || !ip.Is4() || ip.IsUnspecified() {
		return "", errors.New("set DNS_IP to the cluster IPv4 resolver")
	}
	return ip.String(), nil
}

func conflist() (string, error) {
	file := os.Getenv("CONFLIST")
	if filepath.Base(file) != file || !strings.HasSuffix(file, ".conflist") {
		return "", errors.New("expected the primary .conflist filename")
	}
	return filepath.Join(confDir, file), nil
}

// A file change invalidates the snapshot immediately. Recheck live Cilium
// settings even when the provider has not rewritten the file.
type providerCheck struct {
	validated []byte
	until     time.Time
}

func (p *providerCheck) ready(ctx context.Context) error {
	path, err := conflist()
	if err != nil {
		return err
	}
	if _, err = os.Stat(filepath.Join(binDir, plugin)); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err = p.check(ctx, data); err != nil {
		return err
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "unix", filepath.Join(binDir, socket))
	if err != nil {
		return err
	}
	return c.Close()
}

func (p *providerCheck) check(ctx context.Context, data []byte) error {
	if bytes.Equal(p.validated, data) && time.Now().Before(p.until) {
		return nil
	}
	p.until = time.Time{}
	if err := preflight(ctx, data); err != nil {
		return err
	}
	next, err := rewrite(data, true)
	if err != nil {
		return err
	}
	if !bytes.Equal(next, data) {
		return errors.New("capture plugin missing from primary list")
	}
	p.validated, p.until = data, time.Now().Add(30*time.Second)
	return nil
}

func (r *registration) update(ctx context.Context, add bool) error {
	path := r.path
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected regular provider configuration")
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if add {
		if err = preflight(ctx, old); err != nil {
			return err
		}
	}
	data, err := rewrite(old, add)
	if err != nil {
		return err
	}
	if !add && bytes.Equal(old, r.installed) && len(r.before) > 0 {
		data = r.before
	}
	if bytes.Equal(old, data) {
		if add {
			r.installed = old
		}
		return nil
	}
	if add {
		// On restart the existing registration may belong to the prior installer.
		// Never restore a snapshot that already contained the capture entry.
		detached, e := rewrite(old, false)
		if e != nil {
			return e
		}
		if bytes.Equal(old, detached) {
			r.before = old
			r.installed = data
		}
	}
	return replaceProvider(path, old, data, info.Mode().Perm())
}

func replaceProvider(path string, old, data []byte, mode os.FileMode) error {
	// Refuse to overwrite a detected concurrent change by the provider.
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(old, current) {
		return errors.New("primary CNI configuration changed")
	}
	return atomicfile.Replace(path, data, mode)
}

func rewrite(data []byte, add bool) ([]byte, error) {
	var list map[string]json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("decode CNI list: %w", err)
	}
	var plugins []json.RawMessage
	if err := json.Unmarshal(list["plugins"], &plugins); err != nil {
		return nil, fmt.Errorf("decode plugins: %w", err)
	}
	var keep []json.RawMessage
	for _, p := range plugins {
		var entry struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(p, &entry) != nil || entry.Type == "" {
			return nil, errors.New("missing plugin type")
		}
		switch entry.Type {
		case plugin:
			continue
		case "istio-cni", "linkerd-cni":
			if add {
				return nil, errors.New("competing capture plugin on selected worker")
			}
		}
		keep = append(keep, p)
	}
	if len(keep) == 0 {
		return nil, errors.New("missing primary CNI")
	}
	if add {
		keep = append(keep, json.RawMessage(`{"type":"kora-cni"}`))
	}
	if len(keep) == len(plugins) && bytes.Equal(keep[len(keep)-1], plugins[len(plugins)-1]) {
		return data, nil
	}
	var err error
	list["plugins"], err = json.Marshal(keep)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(list, "", "  ")
}
