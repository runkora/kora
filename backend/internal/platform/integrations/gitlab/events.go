package gitlab

import (
	"cmp"
	"crypto/hmac"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	if !groupPattern.MatchString(group) || (verification != verificationSigning && verification != verificationToken) {
		return nil, ErrInvalidConfig
	}
	return &gitlabAdapter{group: group, verification: verification}, nil
}

// Verify checks the delivery with the source's mode, then refuses a delivery
// whose project or group path is outside the group with ErrOutsideAccount.
func (a *gitlabAdapter) Verify(secret string, headers http.Header, body []byte) error {
	switch a.verification {
	case verificationSigning:
		if err := integrations.VerifyStandardWebhooks(secret, headers, body, time.Now()); err != nil {
			return err
		}
	case verificationToken:
		token := headers.Get("X-Gitlab-Token")
		if token == "" || !hmac.Equal([]byte(token), []byte(secret)) {
			return integrations.ErrSignatureInvalid
		}
	default:
		return integrations.ErrSignatureInvalid
	}
	if !a.insideGroup(body) {
		return integrations.ErrOutsideAccount
	}
	return nil
}

// groupMemberEvents are the event_name values of a group webhook's member
// events. Their payload names the group by its last path segment only.
var groupMemberEvents = []string{
	"user_add_to_group", "user_remove_from_group", "user_update_for_group",
	"user_access_request_to_group", "user_access_request_denied_for_group",
}

// insideGroup reports whether the payload's full path is the group or under
// it: a project, a project created in the group, a subgroup, or the group of
// a group token event. A member event names no full path and comes only from
// the group's own webhook. Any other payload without a full path is outside.
func (a *gitlabAdapter) insideGroup(body []byte) bool {
	var envelope struct {
		Project struct {
			PathWithNamespace string `json:"path_with_namespace"`
		} `json:"project"`
		Group struct {
			FullPath string `json:"full_path"`
		} `json:"group"`
		PathWithNamespace string `json:"path_with_namespace"`
		FullPath          string `json:"full_path"`
		EventName         string `json:"event_name"`
		ObjectKind        string `json:"object_kind"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return false
	}
	path := cmp.Or(envelope.Project.PathWithNamespace, envelope.PathWithNamespace, envelope.FullPath, envelope.Group.FullPath)
	if path == "" {
		return envelope.ObjectKind == "" && slices.Contains(groupMemberEvents, envelope.EventName)
	}
	path, group := strings.ToLower(path), strings.ToLower(a.group)
	return path == group || strings.HasPrefix(path, group+"/")
}

// CheckSuppliedSecret refuses a signing source's secret that is not a
// Standard Webhooks key. Such a source would refuse every delivery.
func (a *gitlabAdapter) CheckSuppliedSecret(secret string) error {
	if a.verification != verificationSigning {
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

// EventType is the body's object_kind, such as note, else the event_name of a
// group-level event. A confidential issue or comment keeps its own type, so a
// trigger opts in to confidential content.
func (a *gitlabAdapter) EventType(_ http.Header, body []byte) string {
	var envelope struct {
		ObjectKind string `json:"object_kind"`
		EventType  string `json:"event_type"`
		EventName  string `json:"event_name"`
	}
	_ = json.Unmarshal(body, &envelope)
	if envelope.EventType == "confidential_issue" || envelope.EventType == "confidential_note" {
		return envelope.EventType
	}
	return cmp.Or(envelope.ObjectKind, envelope.EventName)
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
