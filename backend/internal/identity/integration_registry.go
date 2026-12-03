package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ErrIntegrationSecretMissing is returned when the operator has not mounted a
// secret an integration's account linking needs.
var ErrIntegrationSecretMissing = errors.New("integration secret is not mounted")

// RegisteredIntegration is the part of an integrations.json entry identity reads.
type RegisteredIntegration struct {
	TenantID    string `json:"tenant_id"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	UID         string `json:"uid"`
	Provider    string `json:"provider"`
	DisplayName string `json:"display_name"`
	// EndpointPins is the verified address of each Service a declared endpoint names.
	EndpointPins   map[string]string `json:"endpoint_pins"`
	AccountLinking *AccountLinking   `json:"account_linking"`
}

// AccountLinking is an integration's sign-in client. A nil block means the
// integration has account linking off.
type AccountLinking struct {
	ClientID      string `json:"client_id"`
	EmailMatching bool   `json:"email_matching"`
	// ExternalAccount is the outside account the integration connects: the
	// GitHub owner, the Slack team id, the Plane workspace slug, the GitLab
	// group path or the Atlassian site's cloudId.
	ExternalAccount string `json:"external_account"`
	AuthorizeURL    string `json:"authorize_url"`
	TokenURL        string `json:"token_url"`
	APIURL          string `json:"api_url"`
}

// ref is the name and UID a link row must carry to be in use.
func (in RegisteredIntegration) ref() IntegrationRef {
	return IntegrationRef{Name: in.Name, UID: in.UID, EmailMatching: in.AccountLinking != nil && in.AccountLinking.EmailMatching}
}

// IntegrationRegistry reads the kora-integrations registry and the
// kora-integration-secrets mount the operator writes. It re-reads the registry
// when its modification time or size changes and reads a secret at each use.
// A registry that fails to parse, or disappears, keeps the last good contents.
type IntegrationRegistry struct {
	path       string
	secretsDir string
	logger     logging.Logger

	mu      sync.Mutex
	modTime time.Time
	size    int64
	entries []RegisteredIntegration
}

// NewIntegrationRegistry returns the registry at path with secrets under secretsDir.
func NewIntegrationRegistry(path, secretsDir string, logger logging.Logger) *IntegrationRegistry {
	return &IntegrationRegistry{path: path, secretsDir: secretsDir, logger: logger}
}

// Get returns the tenant's integration with the name.
func (r *IntegrationRegistry) Get(tenantID, name string) (RegisteredIntegration, bool) {
	for _, in := range r.load() {
		if in.TenantID == tenantID && in.Name == name {
			return in, true
		}
	}
	return RegisteredIntegration{}, false
}

// Linkable returns the tenant's integrations that have account linking on,
// sorted by name.
func (r *IntegrationRegistry) Linkable(tenantID string) []RegisteredIntegration {
	var out []RegisteredIntegration
	for _, in := range r.load() {
		if in.TenantID == tenantID && in.AccountLinking != nil {
			out = append(out, in)
		}
	}
	slices.SortFunc(out, func(a, b RegisteredIntegration) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// ClientSecret returns the integration's sign-in client secret.
func (r *IntegrationRegistry) ClientSecret(in RegisteredIntegration) (string, error) {
	return r.secret(in, "client-secret")
}

// BotToken returns the integration's bot token, which reads senders' emails,
// names and memberships.
func (r *IntegrationRegistry) BotToken(in RegisteredIntegration) (string, error) {
	return r.secret(in, "bot-token")
}

// secret reads the Secret key <namespace>.<name>.<kind> from the mount.
func (r *IntegrationRegistry) secret(in RegisteredIntegration, kind string) (string, error) {
	key := in.Namespace + "." + in.Name + "." + kind
	if r.secretsDir == "" || in.Namespace == "" || key != filepath.Base(key) {
		return "", fmt.Errorf("%w: %s", ErrIntegrationSecretMissing, key)
	}
	data, err := os.ReadFile(filepath.Join(r.secretsDir, key)) // #nosec G304 -- the key is one path element under the mount
	value := strings.TrimSpace(string(data))
	if err != nil || value == "" {
		return "", fmt.Errorf("%w: %s", ErrIntegrationSecretMissing, key)
	}
	return value, nil
}

func (r *IntegrationRegistry) load() []RegisteredIntegration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.path == "" {
		return nil
	}
	info, err := os.Stat(r.path)
	if err != nil {
		return r.entries
	}
	if !r.modTime.IsZero() && info.ModTime().Equal(r.modTime) && info.Size() == r.size {
		return r.entries
	}
	// A file that fails to parse is not read again until it changes.
	r.modTime, r.size = info.ModTime(), info.Size()
	var entries []RegisteredIntegration
	data, err := os.ReadFile(r.path)
	if err == nil {
		err = json.Unmarshal(data, &entries)
	}
	if err != nil {
		r.logger.Error(context.Background(), "integration registry is unreadable, keeping the last good contents",
			logging.Field{Key: "path", Value: r.path}, logging.Field{Key: "error", Value: err.Error()})
		return r.entries
	}
	r.entries = entries
	return entries
}
