package koramcp

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// registerSkillTools wires the read tools for skill Marketplaces and skills that
// skills-service serves.
func registerSkillTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "skills.marketplaces.list",
		"List the skill Marketplaces the tenant can use: slug, origin, repository, ref, "+
			"last synced commit and skill count. A Marketplace not yet crawled has no commit or count.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/marketplaces", nil))
		})

	addTool(srv, "skills.list",
		"List skills across the tenant's Marketplaces, one page at a time. It returns each skill's path, name, "+
			"title, description, tags and tools, with the total. Narrow it with marketplace (a slug from "+
			"skills.marketplaces.list) or search; page with offset and limit (default 10, at most 100). "+
			"Read a skill's SKILL.md with skills.get.",
		func(ctx context.Context, a skillsListArgs) (*sdk.CallToolResult, error) {
			q := url.Values{}
			if a.Marketplace != "" {
				q.Set("marketplace", a.Marketplace)
			}
			if a.Search != "" {
				q.Set("search", a.Search)
			}
			if a.Offset != 0 {
				q.Set("offset", strconv.Itoa(a.Offset))
			}
			if a.Limit != 0 {
				q.Set("limit", strconv.Itoa(a.Limit))
			}
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/marketplaces/skills", q))
		})

	addTool(srv, "skills.get",
		"Read one skill: its metadata, the SKILL.md content and the list of its supporting files. "+
			"Take marketplace and path from skills.list.",
		func(ctx context.Context, a skillsGetArgs) (*sdk.CallToolResult, error) {
			path := "/v1/marketplaces/" + url.PathEscape(a.Marketplace) + "/skills/" + escapeSegments(a.Path)
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, path, nil))
		})
}

// escapeSegments escapes each segment of a slash-separated path.
func escapeSegments(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

type skillsListArgs struct {
	Marketplace string `json:"marketplace,omitempty" jsonschema:"only skills of this Marketplace slug (optional, see skills.marketplaces.list)"`
	Search      string `json:"search,omitempty" jsonschema:"only skills matching this text (optional)"`
	Offset      int    `json:"offset,omitempty" jsonschema:"skills to skip (optional, default 0)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"skills per page (optional, default 10, at most 100)"`
}

type skillsGetArgs struct {
	Marketplace string `json:"marketplace" jsonschema:"the Marketplace slug, from skills.list"`
	Path        string `json:"path" jsonschema:"the skill's path in the Marketplace, from skills.list, for example skills/pdf"`
}
