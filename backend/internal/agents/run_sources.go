package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// RunSourceKind says what a RunSource link points at.
type RunSourceKind string

const (
	RunSourceTrigger     RunSourceKind = "trigger"
	RunSourcePullRequest RunSourceKind = "pull_request"
	RunSourceRepository  RunSourceKind = "repository"
	RunSourceBranch      RunSourceKind = "branch"
	RunSourceIssue       RunSourceKind = "issue"
	RunSourceThread      RunSourceKind = "thread"
	RunSourceLink        RunSourceKind = "link"
)

// RunSource is a link to something that started or joined a run: the event that
// triggered it, the pull request, repository or branch the event names, or a
// source another run in its link chain holds.
// See docs/adr/2026-11-07-run-sources.md and docs/adr/2026-12-07-run-linking.md.
type RunSource struct {
	Kind  RunSourceKind `json:"kind"`
	URL   string        `json:"url"`
	Label string        `json:"label"`
	// Provider names the system the link points into, so the UI can show its icon.
	Provider RunSourceProvider `json:"provider,omitempty"`
	// Object is the outside object the link is about, nil for a link to none.
	Object *RunObject `json:"object,omitempty"`
	// Origin is how kora obtained the source. Empty reads as direct. Only kora-agents sets it.
	Origin RunSourceOrigin `json:"origin,omitempty"`
	// FromRun is the run whose own source an inherited source copies. Only kora-agents sets it.
	FromRun string `json:"from_run,omitempty"`
}

// RunObject is an outside object by its tenant-wide key, <provider>:<instance>/<path>.
type RunObject struct {
	Key  string        `json:"key"`
	Kind RunSourceKind `json:"kind"`
	// Ref is the short reference people write in text, such as KORA-12.
	Ref        string `json:"ref,omitempty"`
	Linkable   bool   `json:"linkable"`
	ExternalID string `json:"external_id,omitempty"`
}

// Provider is the provider part of the key.
func (o RunObject) Provider() string {
	p, _, _ := strings.Cut(o.Key, ":")
	return p
}

// RunReference is a short reference to an outside object that a delivery's
// text cites, such as KORA-12 in a branch name. Field is branch or title.
type RunReference struct {
	Provider RunSourceProvider `json:"provider"`
	Ref      string            `json:"ref"`
	Field    string            `json:"field"`
}

// maxInferredObjects bounds the held objects one request's references link.
const maxInferredObjects = 3

// authorizeRunReferences validates the references of a start or join request.
// Like sources, only a SERVICE principal may send them.
func authorizeRunReferences(ctx context.Context, refs []RunReference) error {
	if len(refs) == 0 {
		return nil
	}
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil || claims.Kora.PrincipalType != token.PrincipalTypeService {
		return ErrRunSourcesRefused
	}
	if len(refs) > agentsclient.MaxRunReferencesPerRequest {
		return fmt.Errorf("%w: at most %d references per request", ErrRunSourcesInvalid, agentsclient.MaxRunReferencesPerRequest)
	}
	for i, r := range refs {
		switch {
		case r.Provider == "" || !validSourceProvider(r.Provider):
			return fmt.Errorf("%w: reference %d has unknown provider %q", ErrRunSourcesInvalid, i, r.Provider)
		case strings.TrimSpace(r.Ref) == "" || utf8.RuneCountInString(r.Ref) > agentsclient.MaxRunReferenceRunes:
			return fmt.Errorf("%w: reference %d ref must be 1 to %d characters", ErrRunSourcesInvalid, i, agentsclient.MaxRunReferenceRunes)
		case r.Field != "branch" && r.Field != "title":
			return fmt.Errorf("%w: reference %d field must be branch or title", ErrRunSourcesInvalid, i)
		}
	}
	return nil
}

// RunSourceOrigin is how kora obtained a source.
type RunSourceOrigin string

// The origins, highest first. A source with a higher origin replaces one with a lower origin.
const (
	RunSourceDirect    RunSourceOrigin = "direct"
	RunSourceObserved  RunSourceOrigin = "observed"
	RunSourceInferred  RunSourceOrigin = "inferred"
	RunSourceInherited RunSourceOrigin = "inherited"
)

// rank orders origins for a conflict. An empty origin is direct.
func (o RunSourceOrigin) rank() int {
	switch o {
	case RunSourceObserved:
		return 3
	case RunSourceInferred:
		return 2
	case RunSourceInherited:
		return 1
	default:
		return 4
	}
}

// RunSourceProvider is the system a RunSource link points into. Empty when unknown.
type RunSourceProvider string

const (
	RunSourceProviderGitHub       RunSourceProvider = "github"
	RunSourceProviderSlack        RunSourceProvider = "slack"
	RunSourceProviderAlertmanager RunSourceProvider = "alertmanager"
	RunSourceProviderPlane        RunSourceProvider = "plane"
	RunSourceProviderGitLab       RunSourceProvider = "gitlab"
	RunSourceProviderAtlassian    RunSourceProvider = "atlassian"
)

// maxRunSourcesPerRun bounds runs.sources; later joins past it are dropped.
// The per-request limits are agentsclient's, which kora-triggers reads too.
const maxRunSourcesPerRun = 50

// maxInheritedFill is the count of sources past which a run takes no inherited
// source. The rest stay free for the run's own joins and observations.
const maxInheritedFill = maxRunSourcesPerRun - agentsclient.MaxRunSourcesPerRequest

var (
	// ErrRunSourcesRefused is returned when a caller that is not a SERVICE principal sends sources.
	ErrRunSourcesRefused = errors.New("only a service principal may record run sources")
	// ErrRunSourcesInvalid is returned when a source is malformed or over a limit.
	ErrRunSourcesInvalid = errors.New("invalid run sources")
)

// authorizeRunSources validates the sources of a start or join request. An empty
// list is always allowed. Sources are an audit record of why a run exists, so
// only a SERVICE principal may write them, like trigger attribution. The result
// is de-duplicated by object key, then URL.
func authorizeRunSources(ctx context.Context, sources []RunSource) ([]RunSource, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil || claims.Kora.PrincipalType != token.PrincipalTypeService {
		return nil, ErrRunSourcesRefused
	}
	if len(sources) > agentsclient.MaxRunSourcesPerRequest {
		return nil, fmt.Errorf("%w: at most %d sources per request", ErrRunSourcesInvalid, agentsclient.MaxRunSourcesPerRequest)
	}
	for i, s := range sources {
		if err := validateRunSource(s); err != nil {
			return nil, fmt.Errorf("%w: source %d %w", ErrRunSourcesInvalid, i, err)
		}
	}
	return mergeRunSources(nil, sources), nil
}

// errRunSourceField describes a malformed source. It is wrapped in ErrRunSourcesInvalid.
var errRunSourceField = errors.New("is invalid")

// errRunObjectInvalid describes a malformed object. It is wrapped in ErrRunSourcesInvalid.
var errRunObjectInvalid = errors.New("object is invalid")

// validateRunSource checks one source a client sends.
func validateRunSource(s RunSource) error {
	switch {
	case !validSourceKind(s.Kind):
		return fmt.Errorf("%w: unknown kind %q", errRunSourceField, s.Kind)
	case s.Origin != "" || s.FromRun != "":
		return fmt.Errorf("%w: origin and from_run are written by kora-agents only", errRunSourceField)
	case !validSourceProvider(s.Provider):
		return fmt.Errorf("%w: unknown provider %q", errRunSourceField, s.Provider)
	case strings.TrimSpace(s.Label) == "" || utf8.RuneCountInString(s.Label) > agentsclient.MaxRunSourceLabelRunes:
		return fmt.Errorf("%w: label must be 1 to %d characters", errRunSourceField, agentsclient.MaxRunSourceLabelRunes)
	case len(s.URL) > agentsclient.MaxRunSourceURLBytes:
		return fmt.Errorf("%w: url is too long", errRunSourceField)
	case !agentsclient.ValidRunSourceURL(s.URL):
		return fmt.Errorf("%w: url must be an absolute https url", errRunSourceField)
	}
	return validateRunObject(s.Object)
}

func validSourceKind(k RunSourceKind) bool {
	switch k {
	case RunSourceTrigger, RunSourcePullRequest, RunSourceRepository, RunSourceBranch, RunSourceIssue, RunSourceThread, RunSourceLink:
		return true
	}
	return false
}

// validateRunObject checks an object's key, kind and sizes. A nil object is valid.
func validateRunObject(o *RunObject) error {
	if o == nil {
		return nil
	}
	provider, rest, ok := strings.Cut(o.Key, ":")
	switch {
	case !ok || rest == "" || !strings.Contains(rest, "/") || len(o.Key) > agentsclient.MaxRunObjectKeyBytes:
		return fmt.Errorf("%w: key must be <provider>:<instance>/<path> of at most %d bytes", errRunObjectInvalid, agentsclient.MaxRunObjectKeyBytes)
	case !validSourceProvider(RunSourceProvider(provider)) || provider == "":
		return fmt.Errorf("%w: key has unknown provider %q", errRunObjectInvalid, provider)
	case o.Kind == RunSourceTrigger || !validSourceKind(o.Kind):
		return fmt.Errorf("%w: unknown kind %q", errRunObjectInvalid, o.Kind)
	case utf8.RuneCountInString(o.Ref) > agentsclient.MaxRunObjectRefRunes || utf8.RuneCountInString(o.ExternalID) > agentsclient.MaxRunObjectExternalIDRunes:
		return fmt.Errorf("%w: ref and external_id are at most %d characters", errRunObjectInvalid, agentsclient.MaxRunObjectRefRunes)
	}
	return nil
}

func validSourceProvider(p RunSourceProvider) bool {
	switch p {
	case "", RunSourceProviderGitHub, RunSourceProviderSlack, RunSourceProviderAlertmanager, RunSourceProviderPlane, RunSourceProviderGitLab,
		RunSourceProviderAtlassian:
		return true
	}
	return false
}

// sourceKey is what two sources of one run are deduplicated by: the object key when there is one, else the URL.
func sourceKey(s RunSource) string {
	if s.Object != nil {
		return "object:" + s.Object.Key
	}
	return "url:" + s.URL
}

// mergeRunSources adds add to existing. A source whose key the run holds
// replaces it in place when its origin is higher, and is skipped otherwise. An
// inherited source is added only while the run holds fewer than
// maxInheritedFill sources, and no source past maxRunSourcesPerRun. The result
// is never nil.
func mergeRunSources(existing, add []RunSource) []RunSource {
	out := make([]RunSource, 0, len(existing)+len(add))
	at := make(map[string]int, len(existing)+len(add))
	for n, s := range slices.Concat(existing, add) {
		k := sourceKey(s)
		if i, ok := at[k]; ok {
			if s.Origin.rank() > out[i].Origin.rank() {
				out[i] = s
			}
			continue
		}
		// The limits apply to added sources only. A stored list is kept whole.
		limit := maxRunSourcesPerRun
		if s.Origin == RunSourceInherited {
			limit = maxInheritedFill
		}
		if n >= len(existing) && len(out) >= limit {
			continue
		}
		at[k] = len(out)
		out = append(out, s)
	}
	return out
}
