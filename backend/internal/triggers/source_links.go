package triggers

import (
	"context"
	"encoding/json"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// metaSourceLinks is the reserved meta key that carries a delivery's run source
// links, JSON-encoded, from fanOut to the worker that starts or joins the run.
// It is not a catalog field: no trigger template or condition reads it.
const metaSourceLinks = "meta.source_links"

// sourceKindTrigger is the run source kind of the thing that fired, as kora-agents stores it.
const sourceKindTrigger = "trigger"

// sourceProviderAlertmanager is a run source provider, as kora-agents stores it. The UI picks a link's icon by provider.
const sourceProviderAlertmanager = "alertmanager"

// sourceLinker is implemented by adapters that can point at what a delivery
// came from. doc is the document triggers read: the decoded payload, or the
// chat document for a chat adapter.
type sourceLinker interface {
	// SourceLinks returns the links the delivery names, or nil when it names none.
	SourceLinks(eventType string, doc any) []agentsclient.RunSource
}

// keyedLinker is implemented by adapters whose link label shows a key of an
// outside object the payload names by id only, such as a Plane project's
// identifier. Identity reads the key with the integration's bot token.
type keyedLinker interface {
	// LinkKeyObject returns the object whose key the label shows, "" for none.
	LinkKeyObject(eventType string, doc any) string
	// KeyedSourceLinks returns the links with the label built from key. An
	// empty key gives the label SourceLinks gives.
	KeyedSourceLinks(eventType string, doc any, key string) []agentsclient.RunSource
}

// objectKeys is the identity call that reads an object's key.
type objectKeys interface {
	ResolveObjectKey(ctx context.Context, bearer, tenantID, integration, object string) (string, error)
}

// SetObjectKeys turns keyed link labels on. It uses the token SetSenderLinks sets.
func (s *Service) SetObjectKeys(keys objectKeys) { s.objectKeys = keys }

// deliveryLinks returns a delivery's links. An integration's source asks
// identity for the key a label shows. Without the key, a failed lookup or a
// slow one, the label is the adapter's own.
func (s *Service) deliveryLinks(ctx context.Context, src WebhookSource, adapter SourceAdapter, eventType string, doc any) []agentsclient.RunSource {
	kl, ok := adapter.(keyedLinker)
	if !ok || doc == nil || src.Integration == "" || s.objectKeys == nil || s.senderToken == nil {
		return sourceLinks(adapter, eventType, doc)
	}
	object := kl.LinkKeyObject(eventType, doc)
	if object == "" {
		return sourceLinks(adapter, eventType, doc)
	}
	ctx, cancel := context.WithTimeout(ctx, senderResolveTimeout)
	defer cancel()
	key := ""
	tok, err := s.senderToken(ctx)
	if err == nil {
		key, err = s.objectKeys.ResolveObjectKey(ctx, tok, src.TenantID, src.Integration, object)
	}
	if err != nil {
		key = ""
		s.logger.Warn(ctx, "could not read the key a source link shows",
			logging.Field{Key: "source_id", Value: src.ID}, logging.Field{Key: "error", Value: err.Error()})
	}
	return kl.KeyedSourceLinks(eventType, doc, key)
}

// sourceLinks asks the adapter for a delivery's links.
func sourceLinks(adapter SourceAdapter, eventType string, doc any) []agentsclient.RunSource {
	sl, ok := adapter.(sourceLinker)
	if !ok || doc == nil {
		return nil
	}
	return sl.SourceLinks(eventType, doc)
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

// SourceLinks links the alert's generator, else the Alertmanager itself.
func (a *alertmanagerAdapter) SourceLinks(_ string, doc any) []agentsclient.RunSource {
	link := resolvePath(doc, "alerts.0.generatorURL")
	if link == "" {
		link = resolvePath(doc, "externalURL")
	}
	if link == "" {
		return nil
	}
	return []agentsclient.RunSource{{Kind: sourceKindTrigger, URL: link, Label: "Alert", Provider: sourceProviderAlertmanager}}
}

// SourceLinks renders the source's link templates. A link kora-agents would
// refuse is left off: one bad link refuses the whole start or join.
func (a *genericAdapter) SourceLinks(_ string, doc any) []agentsclient.RunSource {
	if a.cfg.Attribution == nil {
		return nil
	}
	var out []agentsclient.RunSource
	for _, l := range a.cfg.Attribution.Links {
		link := renderAttribution(l.URL, doc)
		label := clampRunes(renderAttribution(l.Label, doc), agentsclient.MaxRunSourceLabelRunes)
		if label == "" || len(link) > agentsclient.MaxRunSourceURLBytes || !agentsclient.ValidRunSourceURL(link) {
			continue
		}
		out = append(out, agentsclient.RunSource{Kind: sourceKindTrigger, URL: link, Label: label})
	}
	return out
}

// addSourceLinks records the delivery's links in meta, when it has any.
func addSourceLinks(meta map[string]string, links []agentsclient.RunSource) {
	if encoded := encodeSourceLinks(links); encoded != "" {
		meta[metaSourceLinks] = encoded
	}
}
