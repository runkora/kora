package integrations

import (
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/runkora/kora/backend/internal/platform/observability"
)

// maxSpanSourceKeys bounds the object keys one span lists.
const maxSpanSourceKeys = 10

// SpanObject is an object a span describes, by its key, kind and short reference.
type SpanObject struct {
	Key  string
	Kind ObjectKind
	Ref  string
}

// SpanAttributes describe the objects on a span: every key and provider, the
// first issue's reference, and semconv vcs.* for the first pull request or
// branch. They are span attributes only and never metric dimensions.
func SpanAttributes(objs []SpanObject) []attribute.KeyValue {
	if len(objs) == 0 {
		return nil
	}
	var keys, providers []string
	for _, o := range objs {
		provider, _, _ := strings.Cut(o.Key, ":")
		if len(keys) < maxSpanSourceKeys {
			keys = append(keys, o.Key)
		}
		if !slices.Contains(providers, provider) {
			providers = append(providers, provider)
		}
	}
	attrs := []attribute.KeyValue{observability.SourceKeysKey.StringSlice(keys), observability.SourceProvidersKey.StringSlice(providers)}
	if i := slices.IndexFunc(objs, func(o SpanObject) bool { return o.Kind == ObjectIssue && o.Ref != "" }); i >= 0 {
		attrs = append(attrs, observability.IssueKeyKey.String(objs[i].Ref))
	}
	return append(attrs, vcsAttributes(objs)...)
}

// vcsAttributes are semconv vcs.* for the first GitHub or GitLab pull request,
// else the first branch. A branch of the same repository adds its head ref.
func vcsAttributes(objs []SpanObject) []attribute.KeyValue {
	var change, branch *vcsObject
	for _, o := range objs {
		v, ok := parseVCSObject(o)
		switch {
		case !ok:
		case o.Kind == ObjectPullRequest && change == nil:
			change = &v
		case o.Kind == ObjectBranch && branch == nil:
			branch = &v
		}
	}
	primary := change
	if primary == nil {
		primary = branch
	}
	if primary == nil {
		return nil
	}
	attrs := []attribute.KeyValue{
		semconv.VCSProviderNameKey.String(primary.provider),
		semconv.VCSRepositoryURLFull("https://" + primary.host + "/" + primary.owner + "/" + primary.name),
		semconv.VCSOwnerName(primary.owner),
		semconv.VCSRepositoryName(primary.name),
	}
	if primary.change != "" {
		attrs = append(attrs, semconv.VCSChangeID(primary.change))
	}
	if branch != nil && branch.host == primary.host && branch.owner == primary.owner && branch.name == primary.name {
		attrs = append(attrs, semconv.VCSRefHeadName(branch.ref))
	}
	return attrs
}

type vcsObject struct {
	provider, host, owner, name, change, ref string
}

// parseVCSObject reads a GitHub or GitLab pull request or branch key, such as
// github:github.com/acme/api#12 or gitlab:gitlab.com/group/sub/proj@feature.
func parseVCSObject(o SpanObject) (vcsObject, bool) {
	provider, rest, _ := strings.Cut(o.Key, ":")
	host, path, ok := strings.Cut(rest, "/")
	if !ok || (provider != "github" && provider != "gitlab") {
		return vcsObject{}, false
	}
	v := vcsObject{provider: provider, host: host}
	switch o.Kind {
	case ObjectPullRequest:
		i := strings.LastIndexAny(path, "#!")
		if i < 0 {
			return vcsObject{}, false
		}
		path, v.change = path[:i], path[i+1:]
	case ObjectBranch:
		path, v.ref, ok = strings.Cut(path, "@")
		if !ok {
			return vcsObject{}, false
		}
	default:
		return vcsObject{}, false
	}
	slash := strings.LastIndex(path, "/")
	if slash <= 0 {
		return vcsObject{}, false
	}
	v.owner, v.name = path[:slash], path[slash+1:]
	return v, true
}
