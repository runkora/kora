package gitlab

import (
	"crypto/hmac"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Source config keys the GitLab definition projects.
const (
	groupKey        = "group"
	verificationKey = "verification"
)

// ErrInvalidConfig is returned for a source config without a group or a verification mode.
var ErrInvalidConfig = errors.New("a gitlab source config needs group and verification (signing or token)")

// gitlabAdapter receives the webhooks of one GitLab group.
type gitlabAdapter struct {
	// group is the group's full path, and verification the mode. Both are ""
	// for the registered adapter, which refuses every delivery.
	group        string
	verification string
	// now is the clock for the signing window. nil means time.Now.
	now func() time.Time
}

func (a *gitlabAdapter) Provider() string { return Provider }

// ValidateConfig accepts the config the GitLab definition projects.
func (a *gitlabAdapter) ValidateConfig(config map[string]any) error {
	_, err := a.ForSource(config)
	return err
}

// ForSource returns the adapter for a source whose config names its group and mode.
func (a *gitlabAdapter) ForSource(config map[string]any) (integrations.EventAdapter, error) {
	group, _ := config[groupKey].(string)
	verification, _ := config[verificationKey].(string)
	if !groupPattern.MatchString(group) || (verification != VerificationSigning && verification != VerificationToken) {
		return nil, ErrInvalidConfig
	}
	return &gitlabAdapter{group: group, verification: verification, now: a.now}, nil
}

// Verify checks the delivery with the source's mode, then refuses a delivery
// from a project outside the group with ErrOutsideAccount.
func (a *gitlabAdapter) Verify(secret string, headers http.Header, body []byte) error {
	switch a.verification {
	case VerificationSigning:
		now := time.Now
		if a.now != nil {
			now = a.now
		}
		if err := integrations.VerifyStandardWebhooks(secret, headers, body, now()); err != nil {
			return err
		}
	case VerificationToken:
		token := headers.Get("X-Gitlab-Token")
		if token == "" || !hmac.Equal([]byte(token), []byte(secret)) {
			return integrations.ErrSignatureInvalid
		}
	default:
		return integrations.ErrSignatureInvalid
	}
	var envelope struct {
		Project struct {
			PathWithNamespace string `json:"path_with_namespace"`
		} `json:"project"`
	}
	_ = json.Unmarshal(body, &envelope)
	if !strings.HasPrefix(strings.ToLower(envelope.Project.PathWithNamespace), strings.ToLower(a.group)+"/") {
		return integrations.ErrOutsideAccount
	}
	return nil
}

// CheckSuppliedSecret refuses a signing source's secret that is not a
// Standard Webhooks key. Such a source would refuse every delivery.
func (a *gitlabAdapter) CheckSuppliedSecret(secret string) error {
	if a.verification != VerificationSigning {
		return nil
	}
	if _, err := integrations.StandardWebhooksKey(secret); err != nil {
		return fmt.Errorf("spec.gitlab.webhookVerification is signing: %w", err)
	}
	return nil
}

// DeliveryID is webhook-id, else Idempotency-Key. GitLab keeps both across
// the retries of one delivery.
func (a *gitlabAdapter) DeliveryID(headers http.Header, _ []byte) string {
	if id := headers.Get("webhook-id"); id != "" {
		return id
	}
	return headers.Get("Idempotency-Key")
}

// EventType is the body's object_kind, such as note. A confidential issue or
// comment keeps its own type, so a trigger opts in to confidential content.
func (a *gitlabAdapter) EventType(_ http.Header, body []byte) string {
	var envelope struct {
		ObjectKind string `json:"object_kind"`
		EventType  string `json:"event_type"`
	}
	_ = json.Unmarshal(body, &envelope)
	if envelope.EventType == "confidential_issue" || envelope.EventType == "confidential_note" {
		return envelope.EventType
	}
	return envelope.ObjectKind
}

//go:embed schemas/gitlab.json
var gitlabSchema []byte

// Schema is a hand-written schema of the issue, merge request, note and push
// payloads. GitLab publishes none.
func (a *gitlabAdapter) Schema() []byte { return gitlabSchema }

func (a *gitlabAdapter) ProviderIssuesSecret() {}

// Sender reads the user who caused the event: the user object, or the flat
// user fields of a push. The numeric id is the link key and the username the
// name. A payload names no role.
func (a *gitlabAdapter) Sender(_ string, body any) (integrations.Sender, bool) {
	id, name := integrations.ResolvePath(body, "user.id"), integrations.ResolvePath(body, "user.username")
	if id == "" {
		id, name = integrations.ResolvePath(body, "user_id"), integrations.ResolvePath(body, "user_username")
	}
	if id == "" || name == "" {
		return integrations.Sender{}, false
	}
	return integrations.Sender{ID: a.NormalizeID(name), ExternalID: id, Name: name}, true
}

// NormalizeID lowercases a username. GitLab usernames compare without case.
func (a *gitlabAdapter) NormalizeID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// Roles is empty: a GitLab payload reports no role for its sender.
func (a *gitlabAdapter) Roles() []integrations.SenderRole { return []integrations.SenderRole{} }
