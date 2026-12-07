package triggers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"slices"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// metaSourceLinks is the reserved meta key that carries a delivery's run source
// links, JSON-encoded, from fanOut to the worker that starts or joins the run.
// It is not a catalog field: no trigger template or condition reads it.
const metaSourceLinks = "meta.source_links"

// metaSourceRefs is the reserved meta key that carries the references a
// delivery's text cites, JSON-encoded, like metaSourceLinks.
const metaSourceRefs = "meta.source_refs"

// sourceKindTrigger is the run source kind of the thing that fired, as kora-agents stores it.
const sourceKindTrigger = "trigger"

// sourceProviderAlertmanager is a run source provider, as kora-agents stores it. The UI picks a link's icon by provider.
const sourceProviderAlertmanager = "alertmanager"

// keyedLinker is implemented by adapters whose link label shows a key of an
// outside object the payload names by id only, such as a Plane project's
// identifier. Identity reads the key with the integration's bot token.
type keyedLinker interface {
	// LinkKeyObject returns the object whose key the label shows, "" for none.
	LinkKeyObject(eventType string, doc any) string
	// KeyedObjects returns the sources with the label built from key. An
	// empty key gives the label Objects gives.
	KeyedObjects(eventType string, doc any, key string) []integrations.LinkedSource
}

// objectKeys is the identity call that reads an object's key.
type objectKeys interface {
	ResolveObjectKey(ctx context.Context, bearer, tenantID, integration, object string) (string, error)
}

// SetObjectKeys turns keyed link labels on. It needs the token source
// SetSenderLinks sets, and without it every label is the adapter's own.
func (s *Service) SetObjectKeys(keys objectKeys) { s.objectKeys = keys }

// deliveryLinks returns a matched delivery's links. An integration's source
// asks identity for the key a label shows. Without the key, a failed lookup or
// a slow one, the label is the adapter's own.
func (s *Service) deliveryLinks(ctx context.Context, src WebhookSource, adapter SourceAdapter, eventType string, doc any) []agentsclient.RunSource {
	kl, ok := adapter.(keyedLinker)
	if !ok || doc == nil || src.Integration == "" || s.objectKeys == nil || s.senderToken == nil {
		return sourceLinks(adapter, eventType, doc)
	}
	object := kl.LinkKeyObject(eventType, doc)
	if object == "" {
		return sourceLinks(adapter, eventType, doc)
	}
	key, err := askIdentity(ctx, s.senderToken, func(ctx context.Context, tok string) (string, error) {
		return s.objectKeys.ResolveObjectKey(ctx, tok, src.TenantID, src.Integration, object)
	})
	if err != nil {
		s.logger.Warn(ctx, "could not read the key a source link shows",
			logging.Field{Key: "source_id", Value: src.ID}, logging.Field{Key: "error", Value: err.Error()})
	}
	return runSources(kl.KeyedObjects(eventType, doc, key))
}

// sourceLinks asks the adapter for a delivery's links.
func sourceLinks(adapter SourceAdapter, eventType string, doc any) []agentsclient.RunSource {
	ol, ok := adapter.(integrations.ObjectLinker)
	if !ok || doc == nil {
		return nil
	}
	return runSources(ol.Objects(eventType, doc))
}

// runSources turns an adapter's sources into the run sources kora-agents stores.
func runSources(linked []integrations.LinkedSource) []agentsclient.RunSource {
	if len(linked) == 0 {
		return nil
	}
	out := make([]agentsclient.RunSource, len(linked))
	for i, l := range linked {
		out[i] = agentsclient.RunSource{Kind: l.Kind, URL: l.URL, Label: l.Label, Provider: l.Provider}
		if o := l.Object; o != nil {
			out[i].Object = &agentsclient.RunObject{Key: o.Key(), Kind: string(o.Kind), Ref: o.Ref, Linkable: o.Linkable, ExternalID: o.ExternalID}
		}
	}
	return out
}

// encodeSourceLinks returns links as the meta value, or "" when there are none.
func encodeSourceLinks(links []agentsclient.RunSource) string {
	if len(links) == 0 {
		return ""
	}
	b, err := json.Marshal(links)
	if err != nil {
		return ""
	}
	return string(b)
}

// runLinks are what a start or join records about the delivery: its sources
// and the references its text cites.
type runLinks struct {
	sources    []agentsclient.RunSource
	references []agentsclient.RunReference
}

// linksFromFields decodes the sources and references fanOut stored in a delivery's fields.
func linksFromFields(fields map[string]string) runLinks {
	return runLinks{sources: sourcesFromFields(fields), references: referencesFromFields(fields)}
}

// deliveryReferences matches every integration's references in the text
// fields the delivery's adapter offers. It returns at most
// MaxRunReferencesPerRequest, deduplicated by provider and ref.
func deliveryReferences(adapter SourceAdapter, eventType string, doc any) []agentsclient.RunReference {
	rt, ok := adapter.(integrations.ReferenceText)
	if !ok || doc == nil {
		return nil
	}
	var out []agentsclient.RunReference
	for _, f := range rt.ReferenceText(eventType, doc) {
		for _, d := range integrations.All() {
			if d.Referencer == nil {
				continue
			}
			for _, ref := range d.Referencer.References(f.Value) {
				r := agentsclient.RunReference{Provider: d.Provider, Ref: ref, Field: f.Field}
				seen := slices.ContainsFunc(out, func(o agentsclient.RunReference) bool { return o.Provider == r.Provider && o.Ref == r.Ref })
				if !seen && len(out) < agentsclient.MaxRunReferencesPerRequest && utf8.RuneCountInString(ref) <= agentsclient.MaxRunReferenceRunes {
					out = append(out, r)
				}
			}
		}
	}
	return out
}

// encodeJSON returns v as a meta value, or "" for an empty list.
func encodeJSON[T any](v []T) string {
	if len(v) == 0 {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// referencesFromFields decodes the references fanOut stored. Malformed values yield none.
func referencesFromFields(fields map[string]string) []agentsclient.RunReference {
	raw := fields[metaSourceRefs]
	if raw == "" {
		return nil
	}
	var refs []agentsclient.RunReference
	if err := json.Unmarshal([]byte(raw), &refs); err != nil {
		return nil
	}
	return refs
}

// sourcesFromFields decodes the links fanOut stored in a delivery's fields.
// Missing or malformed values yield none: a run never fails over its links.
func sourcesFromFields(fields map[string]string) []agentsclient.RunSource {
	raw := fields[metaSourceLinks]
	if raw == "" {
		return nil
	}
	var links []agentsclient.RunSource
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return nil
	}
	return links
}

// Objects links the alert's generator, else the Alertmanager itself. The
// object is the alert group, which keeps its key while the alert fires and resolves.
func (a *alertmanagerAdapter) Objects(_ string, doc any) []integrations.LinkedSource {
	link := resolvePath(doc, "alerts.0.generatorURL")
	if link == "" {
		link = resolvePath(doc, "externalURL")
	}
	if link == "" {
		return nil
	}
	src := integrations.LinkedSource{Kind: sourceKindTrigger, URL: link, Label: "Alert", Provider: sourceProviderAlertmanager}
	u, err := url.Parse(resolvePath(doc, "externalURL"))
	if group := resolvePath(doc, "groupKey"); err == nil && u.Host != "" && group != "" {
		sum := sha256.Sum256([]byte(group))
		src.Object = &integrations.Object{
			Provider: sourceProviderAlertmanager, Instance: integrations.ObjectHost(u.Host), Kind: integrations.ObjectLink,
			Path: hex.EncodeToString(sum[:]), Linkable: true,
		}
	}
	return []integrations.LinkedSource{src}
}

// Objects renders the source's link templates. A link kora-agents would
// refuse is left off: one bad link refuses the whole start or join. A generic
// link names no shared object.
func (a *genericAdapter) Objects(_ string, doc any) []integrations.LinkedSource {
	if a.cfg.Attribution == nil {
		return nil
	}
	var out []integrations.LinkedSource
	for _, l := range a.cfg.Attribution.Links {
		link := renderAttribution(l.URL, doc)
		label := clampRunes(renderAttribution(l.Label, doc), agentsclient.MaxRunSourceLabelRunes)
		if label == "" || len(link) > agentsclient.MaxRunSourceURLBytes || !agentsclient.ValidRunSourceURL(link) {
			continue
		}
		out = append(out, integrations.LinkedSource{Kind: sourceKindTrigger, URL: link, Label: label})
	}
	return out
}

// sourceSpanAttributes describe the objects of a delivery's sources on a span.
func sourceSpanAttributes(sources []agentsclient.RunSource) []attribute.KeyValue {
	var objs []integrations.SpanObject
	for _, s := range sources {
		if o := s.Object; o != nil {
			objs = append(objs, integrations.SpanObject{Key: o.Key, Kind: integrations.ObjectKind(o.Kind), Ref: o.Ref})
		}
	}
	return integrations.SpanAttributes(objs)
}
