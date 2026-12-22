package probes

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &readiness{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		assertStatus := func(method, path string, want int) {
			t.Helper()
			response := httptest.NewRecorder()
			p.ServeHTTP(response, httptest.NewRequestWithContext(ctx, method, path, nil))
			if response.Code != want || strings.Contains(response.Body.String(), "sensitive") {
				t.Fatalf("%s %s: got %d %q, want %d", method, path, response.Code, response.Body.String(), want)
			}
		}
		assertStatus("GET", "/readyz", http.StatusNotFound)
		var checks atomic.Int32
		go p.watch(ctx, time.Second, func(ctx context.Context) (time.Time, error) {
			switch checks.Add(1) {
			case 1:
				return time.Now().Add(500 * time.Millisecond), nil
			case 2, 4:
				return time.Time{}, nil
			case 3:
				return time.Time{}, errors.New("sensitive")
			default:
				<-ctx.Done()
				return time.Time{}, nil
			}
		})
		synctest.Wait()
		for range 25 {
			assertStatus("GET", "/readyz", http.StatusOK)
		}
		assertStatus("POST", "/readyz", http.StatusNotFound)
		assertStatus("GET", "/other", http.StatusNotFound)
		if got := checks.Load(); got != 1 {
			t.Fatalf("requests triggered extra checks: %d", got)
		}
		time.Sleep(500 * time.Millisecond)
		assertStatus("GET", "/readyz", http.StatusNotFound)
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		assertStatus("GET", "/readyz", http.StatusOK)
		// An error invalidates a fresh result before it would go stale.
		time.Sleep(time.Second)
		synctest.Wait()
		assertStatus("GET", "/readyz", http.StatusNotFound)
		time.Sleep(time.Second)
		synctest.Wait()
		assertStatus("GET", "/readyz", http.StatusOK)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		assertStatus("GET", "/readyz", http.StatusNotFound)
	})
}

func TestReadinessListenerFailureStopsWorker(t *testing.T) {
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = serve(ctx, l, time.Second, func(context.Context) (time.Time, error) {
		return time.Time{}, nil
	}, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
		t.Fatalf("listener failure: %v, parent: %v", err, ctx.Err())
	}
}
