package github

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// decodeBody decodes a payload as the trigger pipeline does, with numbers kept as json.Number.
func decodeBody(body []byte) any {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil
	}
	return doc
}

func githubSig(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestGitHubAdapter_Verify(t *testing.T) {
	a := &githubAdapter{}
	secret := "shh"
	body := []byte(`{"action":"opened"}`)

	t.Run("valid", func(t *testing.T) {
		h := http.Header{"X-Hub-Signature-256": {githubSig(secret, body)}}
		if err := a.Verify(secret, h, body); err != nil {
			t.Fatalf("expected valid signature, got %v", err)
		}
	})

	t.Run("missing header", func(t *testing.T) {
		if err := a.Verify(secret, http.Header{}, body); !errors.Is(err, integrations.ErrSignatureInvalid) {
			t.Fatalf("expected integrations.ErrSignatureInvalid, got %v", err)
		}
	})

	t.Run("wrong prefix", func(t *testing.T) {
		h := http.Header{"X-Hub-Signature-256": {"sha1=abc"}}
		if err := a.Verify(secret, h, body); !errors.Is(err, integrations.ErrSignatureInvalid) {
			t.Fatalf("expected integrations.ErrSignatureInvalid, got %v", err)
		}
	})

	t.Run("bad hex", func(t *testing.T) {
		h := http.Header{"X-Hub-Signature-256": {"sha256=zzzz"}}
		if err := a.Verify(secret, h, body); !errors.Is(err, integrations.ErrSignatureInvalid) {
			t.Fatalf("expected integrations.ErrSignatureInvalid, got %v", err)
		}
	})

	t.Run("wrong secret", func(t *testing.T) {
		h := http.Header{"X-Hub-Signature-256": {githubSig("other", body)}}
		if err := a.Verify(secret, h, body); !errors.Is(err, integrations.ErrSignatureInvalid) {
			t.Fatalf("expected integrations.ErrSignatureInvalid, got %v", err)
		}
	})

	t.Run("tampered body", func(t *testing.T) {
		h := http.Header{"X-Hub-Signature-256": {githubSig(secret, body)}}
		if err := a.Verify(secret, h, []byte(`{"action":"closed"}`)); !errors.Is(err, integrations.ErrSignatureInvalid) {
			t.Fatalf("expected integrations.ErrSignatureInvalid for tampered body, got %v", err)
		}
	})
}

func TestGitHubAdapter_HeaderExtraction(t *testing.T) {
	a := &githubAdapter{}
	h := http.Header{
		"X-Github-Event":    {"pull_request"},
		"X-Github-Delivery": {"abc-123"},
	}
	if got := a.EventType(h, nil); got != "pull_request" {
		t.Errorf("EventType = %q, want pull_request", got)
	}
	if got := a.DeliveryID(h, nil); got != "abc-123" {
		t.Errorf("DeliveryID = %q, want abc-123", got)
	}
	if a.Provider() != Provider {
		t.Errorf("Provider = %q, want %q", a.Provider(), Provider)
	}
}

func TestGitHubAdapter_Sender(t *testing.T) {
	a := &githubAdapter{}
	tests := []struct {
		name      string
		body      string
		wantOK    bool
		wantID    string
		wantRoles []string
	}{
		{
			name:   "issue comment by its author",
			body:   `{"sender":{"login":"Alice"},"comment":{"user":{"login":"alice"},"author_association":"MEMBER"}}`,
			wantOK: true, wantID: "alice", wantRoles: []string{"MEMBER"},
		},
		{
			name:   "review by its author",
			body:   `{"sender":{"login":"bob"},"review":{"user":{"login":"bob"},"author_association":"COLLABORATOR"},"pull_request":{"user":{"login":"carol"},"author_association":"OWNER"}}`,
			wantOK: true, wantID: "bob", wantRoles: []string{"COLLABORATOR"},
		},
		{
			name:   "discussion answer",
			body:   `{"sender":{"login":"dan"},"answer":{"user":{"login":"dan"},"author_association":"OWNER"}}`,
			wantOK: true, wantID: "dan", wantRoles: []string{"OWNER"},
		},
		{
			name:   "pull request opened by its author",
			body:   `{"sender":{"login":"erin"},"pull_request":{"user":{"login":"erin"},"author_association":"CONTRIBUTOR"}}`,
			wantOK: true, wantID: "erin", wantRoles: []string{"CONTRIBUTOR"},
		},
		{
			name:   "pull request labeled by someone else",
			body:   `{"sender":{"login":"frank"},"pull_request":{"user":{"login":"erin"},"author_association":"MEMBER"}}`,
			wantOK: true, wantID: "frank",
		},
		{
			name:   "push carries no association",
			body:   `{"sender":{"login":"gina"},"pusher":{"name":"gina"}}`,
			wantOK: true, wantID: "gina",
		},
		{
			name:   "no sender",
			body:   `{"action":"published"}`,
			wantOK: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, ok := a.Sender("", decodeBody([]byte(tt.body)))
			if ok != tt.wantOK || s.ID != tt.wantID || !slices.Equal(s.Roles, tt.wantRoles) {
				t.Errorf("Sender = (%+v, %v), want id %q roles %v ok %v", s, ok, tt.wantID, tt.wantRoles, tt.wantOK)
			}
		})
	}
}
