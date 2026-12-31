// Package silentpg is a TCP proxy for tests that reproduces a Postgres server that vanished without a FIN or
// RST. Connections open at that moment go silent. Connections opened later work.
package silentpg

import (
	"context"
	"net"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	forward     int32 = iota
	silent            // accept and discard the client's bytes, as a sidecar with a dead upstream does
	dropReplies       // the server gets the query and the client never gets the answer
)

type link struct {
	client, server net.Conn
	mode           atomic.Int32
}

// Proxy forwards to Postgres until Silence or DropReplies.
type Proxy struct {
	ln       net.Listener
	upstream string
	mu       sync.Mutex
	links    []*link
	Sent     atomic.Int64 // client bytes forwarded
	Lost     atomic.Int64 // client bytes sent on a silent connection
}

// New starts a proxy to KORA_TEST_DB_URL and returns it with a pool that connects through it.
func New(t testing.TB, maxConns int32) (*Proxy, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run the silent Postgres tests")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{ln: ln, upstream: u.Host}
	go p.accept()
	u.Host = ln.Addr().String()
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = ln.Close()
		p.Reset()
		pool.Close()
	})
	return p, pool
}

func (p *Proxy) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		s, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", p.upstream)
		if err != nil {
			_ = c.Close()
			continue
		}
		l := &link{client: c, server: s}
		p.mu.Lock()
		p.links = append(p.links, l)
		p.mu.Unlock()
		go p.up(l)
		go p.down(l)
	}
}

func (p *Proxy) up(l *link) {
	buf := make([]byte, 32<<10)
	for {
		n, err := l.client.Read(buf)
		if n > 0 {
			if l.mode.Load() == silent {
				p.Lost.Add(int64(n))
			} else {
				p.Sent.Add(int64(n))
				_, _ = l.server.Write(buf[:n])
			}
		}
		if err != nil {
			_ = l.server.Close()
			return
		}
	}
}

func (p *Proxy) down(l *link) {
	buf := make([]byte, 32<<10)
	for {
		n, err := l.server.Read(buf)
		if n > 0 && l.mode.Load() == forward {
			_, _ = l.client.Write(buf[:n])
		}
		if err != nil {
			// A silent link never tells the client that its server is gone.
			if l.mode.Load() == forward {
				_ = l.client.Close()
			}
			return
		}
	}
}

func (p *Proxy) set(mode int32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.links {
		l.mode.Store(mode)
	}
}

// Silence makes every open connection go silent in both directions.
func (p *Proxy) Silence() { p.set(silent) }

// DropReplies makes every open connection lose the server's answers.
func (p *Proxy) DropReplies() { p.set(dropReplies) }

// EndSessions closes the server side of the silent connections. The client sees nothing.
func (p *Proxy) EndSessions() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.links {
		if l.mode.Load() != forward {
			_ = l.server.Close()
		}
	}
}

// Reset sends an RST on every connection that is not forwarding, as the returned node's kernel does.
func (p *Proxy) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.links {
		if l.mode.Load() != forward {
			_ = l.client.(*net.TCPConn).SetLinger(0)
			_ = l.client.Close()
		}
	}
}

// Eventually polls ok until it holds or d passes.
func Eventually(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}
