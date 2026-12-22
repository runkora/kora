package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/ports"
)

const (
	agentMode   = "agent"
	serviceMode = "service"
	// PATH comes from the CRI and commonly omits /bin/aux on k3s.
	hostPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/bin/aux"
)

type rule struct {
	tool, table, chain, match string
}

func rules(t selection) ([]rule, error) {
	if t.Mode != serviceMode && t.Mode != agentMode {
		return nil, errors.New("unrecognized capture mode")
	}
	dns, err := netip.ParseAddr(t.DNS)
	if err != nil || !dns.Is4() || dns.IsUnspecified() {
		return nil, errors.New("capture requires a cluster IPv4 resolver")
	}
	inbound := "80,3000,8080:8100,9191"
	if t.MCP != "" {
		port, e := strconv.ParseUint(t.MCP, 10, 16)
		if e != nil || port == 0 || t.Mode != serviceMode {
			return nil, errors.New("invalid MCP service port")
		}
		inbound += "," + strconv.FormatUint(port, 10)
	}
	httpPort, tlsPort := strconv.Itoa(ports.CaptureHTTP), strconv.Itoa(ports.CaptureTLS)
	exchange := "--dport " + strconv.Itoa(ports.IdentityExchange) + " -m owner ! --uid-owner 1351 -j REJECT"
	var r []rule
	// Add rules in reverse order at position one. No jump or policy changes in
	// the host namespace. The last OUTPUT redirect also proves installation.
	filter := func(match string) { r = append(r, rule{"iptables", "filter", "OUTPUT", match}) }
	nat := func(match string) { r = append(r, rule{"iptables", "nat", "OUTPUT", match}) }
	// External IPv6 has no authorized route in the IPv4 profile.
	r = append(r,
		rule{"ip6tables", "filter", "OUTPUT", "! -o lo -j REJECT"},
		rule{"ip6tables", "filter", "INPUT", "! -i lo -j DROP"},
		rule{"ip6tables", "filter", "OUTPUT", "-p tcp " + exchange})
	if t.Mode == agentMode {
		filter("-j REJECT")
		filter("-p tcp -o lo -j ACCEPT")
		filter("-p tcp -d 127.0.0.1 -m multiport --dports " + httpPort + "," + tlsPort + " -j ACCEPT")
		filter("-p udp -d " + dns.String() + " --dport 53 -j ACCEPT")
		filter("-p tcp -d " + dns.String() + " --dport 53 -j ACCEPT")
		filter("-p tcp --dport " + strconv.Itoa(ports.WorkloadIssuer) + " -m owner --uid-owner 1350 -j ACCEPT")
		if !t.Sandbox {
			filter("-p tcp --dport " + strconv.Itoa(ports.SandboxExecGRPC) + " -m owner --uid-owner 100 -j ACCEPT")
		}
		filter("-m owner --uid-owner 1200 -j ACCEPT")
		filter("-m conntrack --ctdir REPLY --ctstate ESTABLISHED,RELATED -j ACCEPT")
	}
	filter("-p tcp -o lo " + exchange)
	r = append(r, rule{"iptables", "nat", "PREROUTING", "-p tcp -m multiport --dports " + inbound + " -j REDIRECT --to-ports " + strconv.Itoa(ports.CaptureInbound)})
	if t.Mode == serviceMode {
		nat("-p tcp -m multiport --dports 80,8080:8100,9191 -j REDIRECT --to-ports " + httpPort)
	} else {
		nat("-p tcp -j REDIRECT --to-ports " + httpPort)
		nat("-p tcp --dport 443 -j REDIRECT --to-ports " + tlsPort)
		nat("-p tcp -d " + dns.String() + " --dport 53 -j RETURN")
		nat("-p tcp --dport " + strconv.Itoa(ports.WorkloadIssuer) + " -m owner --uid-owner 1350 -j RETURN")
		if !t.Sandbox {
			nat("-p tcp --dport " + strconv.Itoa(ports.SandboxExecGRPC) + " -m owner --uid-owner 100 -j RETURN")
		}
	}
	nat("-m owner --uid-owner 1200 -j RETURN")
	// Reserve one loopback address for the startup check. Let the actual
	// application redirect handle it, without a probe-only redirect.
	nat("-o lo ! -d 127.0.0.2 -j RETURN")
	return r, nil
}

func apply(ctx context.Context, path string, target selection, check bool) error {
	rs, err := rules(target)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) {
		return errors.New("missing pod network namespace")
	}
	host, err := os.Stat("/proc/self/ns/net")
	if err != nil {
		return err
	}
	pod, err := os.Open(path)
	if err != nil {
		return err
	}
	defer pod.Close()
	info, err := pod.Stat()
	if err != nil {
		return err
	}
	if os.SameFile(host, info) {
		return errors.New("refusing host network capture")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Pin the namespace across all rule checks. The script contains only
	// literals, parsed IP addresses and numeric ports.
	var b strings.Builder
	b.WriteString("export PATH=" + hostPath + "\n")
	for _, r := range rs {
		cmd := r.tool + " -w 2 -t " + r.table
		b.WriteString(cmd + " -C " + r.chain + " " + r.match)
		if !check {
			b.WriteString(" 2>/dev/null || " + cmd + " -I " + r.chain + " 1 " + r.match)
		}
		b.WriteString("\n")
	}
	cmd := exec.CommandContext(ctx, "/bin/nsenter", "--net=/proc/self/fd/3", "/bin/sh", "-ec", b.String())
	cmd.ExtraFiles = []*os.File{pod}
	cmd.Env = []string{"PATH=" + hostPath}
	if out, e := cmd.CombinedOutput(); e != nil {
		return fmt.Errorf("pod network rules: %w: %s", e, out)
	}
	return nil
}
