package toolgateway

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
)

type scopeRegistration struct {
	scopes []routescopes.ScopeDeclaration
	prune  bool
}

type recordingRegistrar struct {
	t     *testing.T
	calls chan scopeRegistration
	fail  atomic.Bool
}

func (r *recordingRegistrar) RegisterWithPrune(_ context.Context, service string, routes []routescopes.RouteScope, scopes []routescopes.ScopeDeclaration, prune bool) error {
	if service != ServiceName || !slices.Equal(routes, CoarseRoutes()) {
		r.t.Errorf("unexpected registration %s %v", service, routes)
	}
	r.calls <- scopeRegistration{scopes, prune}
	if r.fail.Swap(false) {
		return errors.New("policy service unavailable")
	}
	return nil
}

func (r *recordingRegistrar) checkCall(tool string, prune bool) {
	r.t.Helper()
	if len(r.calls) != 1 {
		r.t.Fatalf("got %d registrations, want one", len(r.calls))
	}
	last := <-r.calls
	scopes := scopeSet(last.scopes)
	if _, ok := scopes[mcpInvokeScope]; !ok || last.prune != prune {
		r.t.Fatalf("got %+v, want coarse gate and prune=%t", last, prune)
	}
	if tool == "" {
		if len(scopes) != 1 {
			r.t.Fatalf("want coarse scope only, got %v", scopes)
		}
	} else if _, ok := scopes["mcp:server:"+tool+":use"]; !ok || len(scopes) != 3 {
		r.t.Fatalf("want only %s and its prefixes, got %v", tool, scopes)
	}
}

// A slow discovery can span an entire lease. Renewals must use the last
// completed cycle even as individual server snapshots change underneath it.
func TestPublisherRenewDuringDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		logger := testLogger()
		server := Server{Name: "server"}
		reg := &Registry{loaded: true, servers: []Server{server}}
		i := NewIntrospector(NewUpstreamCredentials("", nil), "test", logger)
		client := &recordingRegistrar{t: t, calls: make(chan scopeRegistration, 2)}
		p := NewPublisher(reg, i, client, logger)
		go routescopes.KeepRegistered(ctx, logger, ServiceName, p.Renew)
		synctest.Wait()
		client.checkCall("", false)

		i.recordResult(ctx, server, serverKey("", server.Name), []Tool{{Name: "first"}}, nil)
		if err := p.Publish(ctx); err != nil {
			t.Fatal(err)
		}
		client.checkCall("first", true)

		i.recordResult(ctx, server, serverKey("", server.Name), []Tool{{Name: "second"}}, nil)
		// The first renewal fails. The next tick must retry before expiry.
		client.fail.Store(true)
		for range 11 {
			time.Sleep(30 * time.Second)
			synctest.Wait()
			client.checkCall("first", false)
		}

		// A new server has not responded. A failed partial publish still becomes
		// the next renewal's desired state, without authorizing a prune.
		reg.servers = append(reg.servers, Server{Name: "pending"})
		client.fail.Store(true)
		if err := p.Publish(ctx); err == nil {
			t.Fatal("publish unexpectedly succeeded")
		}
		client.checkCall("second", false)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		client.checkCall("second", false)
	})
}
