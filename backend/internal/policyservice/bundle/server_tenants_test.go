package bundle

import (
	"context"
	"errors"
	"testing"
	"time"
)

type unreadableRegistry struct{}

func (unreadableRegistry) TenantIDs() []string                      { return nil }
func (unreadableRegistry) TenantForNamespace(string) (string, bool) { return "", false }
func (unreadableRegistry) Err() error                               { return errors.New("parse tenant registry: bad yaml") }
func (unreadableRegistry) Loaded() bool                             { return false }

func TestKnownTenantIDsFailsOnAnUnreadableRegistry(t *testing.T) {
	s := &Server{tenants: unreadableRegistry{}}
	if _, err := s.knownTenantIDs(context.Background(), nil); err == nil {
		t.Error("an unreadable registry with no last good contents was read as no tenants")
	}
}

// TestNewServer_RefusesANonPositiveTimeout pins the constructor's check: a
// rebuild timeout of zero or less would fail every tenant closed on the first tick.
func TestNewServer_RefusesANonPositiveTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("NewServer accepted Timing.Timeout = %v", timeout)
				}
			}()
			NewServer(nil, nil, nil, nil, nil, nil, nil, unreadableRegistry{}, Timing{Interval: time.Second, Timeout: timeout, FailClosedAfter: time.Minute}, nil)
		})
	}
}
