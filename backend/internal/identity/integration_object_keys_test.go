package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeKeys is a reader whose outside system answers object keys.
type fakeKeys struct {
	fakeReader
	keys  map[string]string
	err   error
	calls []string
}

func (f *fakeKeys) ObjectKey(_ context.Context, apiURL, botToken, organization, object string) (string, error) {
	f.calls = append(f.calls, apiURL+" "+botToken+" "+organization+" "+object)
	return f.keys[object], f.err
}

func objectKeyHarness(linking bool) (*linkHarness, *fakeKeys) {
	h := newLinkHarness()
	reader := &fakeKeys{keys: map[string]string{"p-fac": "FAC", "p-con": "CON"}}
	in := RegisteredIntegration{TenantID: "t1", Name: "plane-kora", UID: "uid-pl", Provider: "plane"}
	if linking {
		in.AccountLinking = &AccountLinking{ClientID: "c", ExternalAccount: "kora", APIURL: "https://plane.example"}
		h.source.secrets["plane-kora.bot-token"] = "plane_api_token"
	}
	h.source.entries = append(h.source.entries, in)
	h.svc.providers = func(p, _ string, _ map[string]string) (LinkProvider, bool) {
		if p == "github" {
			// A reader that reads no keys.
			return LinkProvider{Reader: &fakeReader{}}, true
		}
		return LinkProvider{Reader: reader}, p == "plane"
	}
	return h, reader
}

func TestLinkService_ObjectKey(t *testing.T) {
	ctx := context.Background()

	// Found, then a cache hit: two events in one project read Plane once.
	h, reader := objectKeyHarness(true)
	for range 2 {
		if key, err := h.svc.ObjectKey(ctx, "t1", "plane-kora", "p-fac"); err != nil || key != "FAC" {
			t.Fatalf("ObjectKey = %q, %v, want FAC", key, err)
		}
	}
	if len(reader.calls) != 1 || reader.calls[0] != "https://plane.example plane_api_token kora p-fac" {
		t.Errorf("reads = %q, want one with the workspace token", reader.calls)
	}
	if key, _ := h.svc.ObjectKey(ctx, "t1", "plane-kora", "p-con"); key != "CON" || len(reader.calls) != 2 {
		t.Errorf("another project = %q after %d reads, want CON after 2", key, len(reader.calls))
	}

	// A key expires after the TTL and is read again.
	now := time.Now()
	h.svc.objectKeys.now = func() time.Time { return now.Add(objectKeyTTL + time.Minute) }
	if key, _ := h.svc.ObjectKey(ctx, "t1", "plane-kora", "p-fac"); key != "FAC" || len(reader.calls) != 3 {
		t.Errorf("after the TTL = %q after %d reads, want a third read", key, len(reader.calls))
	}

	// A failed read is an error and is not cached.
	h, reader = objectKeyHarness(true)
	reader.err = errors.New("plane is down")
	for range 2 {
		if key, err := h.svc.ObjectKey(ctx, "t1", "plane-kora", "p-fac"); !errors.Is(err, ErrObjectKeyLookupFailed) || key != "" {
			t.Errorf("ObjectKey on a failed read = %q, %v", key, err)
		}
	}
	if len(reader.calls) != 2 {
		t.Errorf("reads = %d, want each failure read again", len(reader.calls))
	}

	// Without account linking identity holds no Plane token and reads nothing.
	h, reader = objectKeyHarness(false)
	if key, err := h.svc.ObjectKey(ctx, "t1", "plane-kora", "p-fac"); err != nil || key != "" || len(reader.calls) != 0 {
		t.Errorf("ObjectKey without linking = %q, %v after %d reads", key, err, len(reader.calls))
	}
	// A provider whose reader reads no keys answers no key.
	if key, err := h.svc.ObjectKey(ctx, "t1", "github-example-org", "x"); err != nil || key != "" {
		t.Errorf("ObjectKey for GitHub = %q, %v", key, err)
	}
}

func TestObjectKeyCache_ClearsWhenFull(t *testing.T) {
	c := newObjectKeyCache()
	for i := range maxObjectKeys {
		c.put(string(rune('a'+i%26))+time.Duration(i).String(), "K")
	}
	c.put("one-more", "K")
	if len(c.entries) != 1 {
		t.Errorf("entries = %d, want the cache cleared before the new key", len(c.entries))
	}
}
