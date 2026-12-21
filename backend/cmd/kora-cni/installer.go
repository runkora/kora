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
)

const (
	binDir  = "/host/bin"
	confDir = "/host/conf"
)

func install(ctx context.Context) error {
	path, err := conflist()
	if err != nil {
		return err
	}
	dns, err := resolver()
	if err != nil {
		return err
	}
	// A lock serializes upgrades. A crash may leave a stale socket inode.
	lock, err := os.Open(binDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	socketPath := filepath.Join(binDir, socket)
	if st, e := os.Lstat(socketPath); e == nil && st.Mode()&os.ModeSocket != 0 {
		if err = os.Remove(socketPath); err != nil {
			return err
		}
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(binDir, socket), Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(filepath.Join(binDir, socket), 0600); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, dns) }()
	binary, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return err
	}
	if err = replace(filepath.Join(binDir, plugin), binary, 0755); err != nil {
		return err
	}
	reg := registration{path: path}
	if err = reg.update(ctx, true); err != nil {
		return err
	}
	return reg.watch(ctx, done, binary)
}

// Track the original provider bytes for a lossless rollback when the
// provider has not changed anything else in the meantime.
type registration struct {
	path              string
	before, installed []byte
}

func (r *registration) watch(ctx context.Context, done <-chan error, binary []byte) error {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var repaired bool
	for {
		select {
		case <-ctx.Done():
			return r.update(ctx, false)
		case err := <-done:
			return err
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(binDir, plugin)); errors.Is(err, os.ErrNotExist) {
				if err = replace(filepath.Join(binDir, plugin), binary, 0755); err != nil {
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
	if err != nil || !bytes.Equal(current, r.before) {
		return false
	}
	return r.update(ctx, true) == nil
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

func ready(ctx context.Context) error {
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
	if err = preflight(ctx, data); err != nil {
		return err
	}
	next, err := rewrite(data, true)
	if err != nil {
		return err
	}
	if !bytes.Equal(next, data) {
		return errors.New("capture plugin missing from primary list")
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "unix", filepath.Join(binDir, socket))
	if err != nil {
		return err
	}
	return c.Close()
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
	return replace(path, data, mode)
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

func replace(path string, contents []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".kora-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(contents); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
