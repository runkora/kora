package triggers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// fieldKeyPattern is the grammar for a field key in templates and match conditions.
var fieldKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)

// decodeBody decodes a delivery body for field resolution. It returns nil
// unless the body is exactly one JSON value.
func decodeBody(body []byte) any {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil
	}
	return doc
}

// referencedKeys lists the field keys a trigger's prompt, coalescing key, join
// key and match condition name.
func referencedKeys(t Trigger) []string {
	keys := placeholderKeys(t.PromptTemplate)
	for _, k := range slices.Concat(placeholderKeys(t.Coalesce.keyTemplate()), placeholderKeys(t.Routing.joinKeyTemplate())) {
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	for _, m := range []map[string][]string{t.MatchCondition, t.MatchContains} {
		for k := range m {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// placeholderKeys lists the distinct keys a template's placeholders name.
func placeholderKeys(tmpl string) []string {
	var keys []string
	for _, m := range templateVarPattern.FindAllStringSubmatch(tmpl, -1) {
		if !slices.Contains(keys, m[1]) {
			keys = append(keys, m[1])
		}
	}
	return keys
}

// triggerFields builds one trigger's field map: the meta fields plus every
// delivery path the trigger references, resolved against the decoded body.
func triggerFields(t Trigger, doc any, meta map[string]string) map[string]string {
	fields := make(map[string]string, len(meta))
	maps.Copy(fields, meta)
	for _, key := range referencedKeys(t) {
		if !strings.HasPrefix(key, metaFieldsPrefix) {
			fields[key] = resolvePath(doc, key)
		}
	}
	return fields
}

// resolvePath returns the value at a dotted path as a string. A missing path resolves empty.
func resolvePath(doc any, key string) string { return integrations.ResolvePath(doc, key) }

// resolveNode returns the decoded value at a dotted path, nil when the path is missing.
func resolveNode(doc any, key string) any { return integrations.ResolveNode(doc, key) }

// validateFieldKeys checks the keys a webhook trigger's prompt and match
// condition name against the key grammar and the known meta fields.
func validateFieldKeys(tmpl string, condition map[string][]string) error {
	for _, k := range referencedKeys(Trigger{PromptTemplate: tmpl, MatchCondition: condition}) {
		if !fieldKeyPattern.MatchString(k) {
			return fmt.Errorf("%w: %q is not a valid field name", ErrValidation, k)
		}
		if strings.HasPrefix(k, metaFieldsPrefix) && !slices.ContainsFunc(metaFields, func(f Field) bool { return f.Path == k }) {
			return fmt.Errorf("%w: %q is not a meta field", ErrValidation, k)
		}
	}
	// The sender is resolved after a delivery matches, so a condition cannot read it.
	for k := range condition {
		if slices.Contains(senderFieldPaths, k) {
			return fmt.Errorf("%w: %q is filled after matching and cannot be a condition", ErrValidation, k)
		}
	}
	return nil
}
