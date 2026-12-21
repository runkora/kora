package koramcp

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// registerSkillTools wires the tools for skill Marketplaces, skills and skill
// bundles that skills-service serves.
func registerSkillTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	registerSkillBundleTools(srv, b, jc)

	addTool(srv, "skills.marketplaces.list",
		"List the skill Marketplaces the tenant can use: slug, origin, repository, ref, "+
			"last synced commit and skill count. A Marketplace not yet crawled has no commit or count.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/marketplaces", nil))
		})

	addTool(srv, "skills.list",
		"List skills across the tenant's Marketplaces, one page at a time. It returns each skill's path, name, "+
			"title, description, tags and tools, with the total. Narrow it with marketplace (a slug from "+
			"skills.marketplaces.list) or search; page with offset and limit (default 10, at most 20). "+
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
				q.Set("limit", strconv.Itoa(min(a.Limit, maxSkillLimit)))
			}
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/marketplaces/skills", q))
		})

	addTool(srv, "skills.get",
		"Read one skill: its metadata, the SKILL.md content and the list of its supporting files. "+
			"Take marketplace and path from skills.list.",
		func(ctx context.Context, a skillsGetArgs) (*sdk.CallToolResult, error) {
			tmpl, params, err := skillGetRoute(a)
			if err != nil {
				return toolError(err), nil
			}
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, tmpl, nil, params...))
		})
}

// skillGetRoute builds the path template and params for one skill. Each path
// segment is its own placeholder, so the client escapes it and the span carries
// the template. Empty, "." and ".." segments are refused: a normalizing proxy
// would otherwise resolve them out of the skills route.
func skillGetRoute(a skillsGetArgs) (string, []string, error) {
	segs := strings.Split(strings.Trim(a.Path, "/"), "/")
	params := append([]string{a.Marketplace}, segs...)
	for _, s := range params {
		if s == "" || s == "." || s == ".." {
			return "", nil, errors.New("marketplace and path must be non-empty and contain no empty, \".\" or \"..\" segments")
		}
	}
	tmpl := "/v1/marketplaces/{marketplace}/skills" + strings.Repeat("/{segment}", len(segs))
	return tmpl, params, nil
}

// maxSkillLimit keeps a skills.list page under the response cap. skills-service
// allows 100 skills a page, and a full page of real descriptions would be cut.
const maxSkillLimit = 20

type skillsListArgs struct {
	Marketplace string `json:"marketplace,omitempty" jsonschema:"only skills of this Marketplace slug (optional, see skills.marketplaces.list)"`
	Search      string `json:"search,omitempty" jsonschema:"only skills matching this text (optional)"`
	Offset      int    `json:"offset,omitempty" jsonschema:"skills to skip (optional, default 0)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"skills per page (optional, default 10, at most 20)"`
}

type skillsGetArgs struct {
	Marketplace string `json:"marketplace" jsonschema:"the Marketplace slug, from skills.list"`
	Path        string `json:"path" jsonschema:"the skill's path in the Marketplace, from skills.list, for example skills/pdf"`
}
