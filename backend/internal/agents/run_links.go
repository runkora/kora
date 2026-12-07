package agents

import (
	"go.opentelemetry.io/otel/attribute"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Run linking joins runs that hold the same outside object into one link
// chain, and copies each run's own sources to every other run in the chain.
// See docs/adr/2026-12-07-run-linking.md.

// runLink is the outcome of linking a run. A zero value means the run is in no chain.
type runLink struct {
	// chainID is the link chain the run belongs to after the link.
	chainID string
	// merged lists the chains that merged into chainID.
	merged []string
	// joined reports whether a run moved into chainID.
	joined bool
	// objects are the objects the run holds for the first time.
	objects []RunSource
}

// publishes reports whether the link records an agents.run.linked event: the
// run is in a chain, and the chain or the run's objects changed.
func (l runLink) publishes() bool {
	return l.chainID != "" && (l.joined || len(l.merged) > 0 || len(l.objects) > 0)
}

// linkMember is a run of a link chain with its stored sources.
type linkMember struct {
	id      string
	sources []RunSource
}

// inheritedSources are the sources run gains from the other members of its
// chain: each member's own sources, marked inherited from that member. A trigger
// source takes its object's kind, so a run does not show another run's trigger
// as its own.
func inheritedSources(runID string, members []linkMember) []RunSource {
	var out []RunSource
	for _, m := range members {
		if m.id == runID {
			continue
		}
		for _, s := range m.sources {
			if s.Origin == RunSourceInherited {
				continue
			}
			s.Origin, s.FromRun = RunSourceInherited, m.id
			if s.Kind == RunSourceTrigger {
				s.Kind = RunSourceLink
				if s.Object != nil {
					s.Kind = s.Object.Kind
				}
			}
			out = append(out, s)
		}
	}
	return out
}

// sourceSpanAttributes describe the objects of sources on a span.
func sourceSpanAttributes(sources []RunSource) []attribute.KeyValue {
	var objs []integrations.SpanObject
	for _, s := range sources {
		if o := s.Object; o != nil {
			objs = append(objs, integrations.SpanObject{Key: o.Key, Kind: integrations.ObjectKind(o.Kind), Ref: o.Ref})
		}
	}
	return integrations.SpanAttributes(objs)
}

// linkOrigin is the origin every source of a link operation shares. A link with
// mixed origins, or with no sources, has none.
func linkOrigin(own []RunSource) (RunSourceOrigin, bool) {
	if len(own) == 0 {
		return "", false
	}
	origin := originOrDirect(own[0].Origin)
	for _, s := range own[1:] {
		if originOrDirect(s.Origin) != origin {
			return "", false
		}
	}
	return origin, true
}
