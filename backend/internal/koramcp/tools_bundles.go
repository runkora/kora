package koramcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// bundleSlugPattern is the DNS label skills-service accepts as a bundle slug.
// Checking it here keeps a crafted slug from reaching the path.
var bundleSlugPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func checkBundleSlug(slug string) error {
	if !bundleSlugPattern.MatchString(slug) {
		return errors.New("slug must be a lowercase DNS label: letters, digits and hyphens, at most 63 characters")
	}
	return nil
}

// registerSkillBundleTools wires the tools that manage skill bundles.
func registerSkillBundleTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	registerBundleList(srv, b, jc)
	registerBundleGet(srv, b, jc)
	registerBundleCreate(srv, b, jc)
	registerBundleUpdate(srv, b, jc)
	registerBundleDelete(srv, b, jc)
}

// registerBundleList wires skills.bundles.list.
func registerBundleList(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "skills.bundles.list",
		"List the tenant's skill bundles, one page at a time: slug, name, source and skill count, "+
			"with the total. Page with offset and limit (default 20, at most 100). Read a bundle's skills with "+
			"skills.bundles.get.",
		func(ctx context.Context, a bundlesListArgs) (*sdk.CallToolResult, error) {
			body, err := jc.Get(ctx, caller(ctx), b.Skills, "/v1/bundles", nil)
			if err != nil {
				return jsonResult(nil, err)
			}
			shaped, err := shapeBundleList(body, a.Offset, a.Limit)
			if err != nil {
				return toolError(err), nil
			}
			return jsonResult(shaped, nil)
		})
}

// registerBundleGet wires skills.bundles.get.
func registerBundleGet(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "skills.bundles.get",
		"Read one skill bundle by slug: its name, description, source and skills.",
		func(ctx context.Context, a bundleSlugArgs) (*sdk.CallToolResult, error) {
			if err := checkBundleSlug(a.Slug); err != nil {
				return toolError(err), nil
			}
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/bundles/{slug}", nil, a.Slug))
		})
}

// registerBundleCreate wires skills.bundles.create.
func registerBundleCreate(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "skills.bundles.create",
		"Create a skill bundle. Each skill is a marketplace slug and a path, both from skills.list. "+
			"Returns the created bundle.",
		func(ctx context.Context, a createBundleArgs) (*sdk.CallToolResult, error) {
			if err := checkBundleSlug(a.Slug); err != nil {
				return toolError(err), nil
			}
			if a.Name == "" {
				return toolError(errors.New("name is required")), nil
			}
			if len(a.Skills) == 0 {
				return toolError(errors.New("skills must list at least one skill")), nil
			}
			return jsonResult(jc.Post(ctx, caller(ctx), b.Skills, "/v1/bundles", a))
		})
}

// registerBundleUpdate wires skills.bundles.update.
func registerBundleUpdate(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "skills.bundles.update",
		"Update a skill bundle by slug. Only the fields you supply change. skills replaces the whole list "+
			"(it cannot be empty: a bundle holds at least one skill); add_skills and remove_skills edit it and cannot be combined with skills. "+
			"A bundle declared by a SkillBundle resource cannot be changed here.",
		func(ctx context.Context, a updateBundleArgs) (*sdk.CallToolResult, error) {
			if err := checkBundleSlug(a.Slug); err != nil {
				return toolError(err), nil
			}
			if a.Skills != nil && (len(a.AddSkills) > 0 || len(a.RemoveSkills) > 0) {
				return toolError(errors.New("skills cannot be combined with add_skills or remove_skills")), nil
			}
			if a.Name == nil && a.Description == nil && a.Skills == nil && len(a.AddSkills) == 0 && len(a.RemoveSkills) == 0 {
				return toolError(errors.New("supply at least one of name, description, skills, add_skills or remove_skills")), nil
			}
			if a.Skills != nil && len(*a.Skills) == 0 {
				return toolError(errors.New("skills cannot be empty: a bundle holds at least one skill; delete the bundle instead")), nil
			}
			body := updateBundleBody{Name: a.Name, Description: a.Description, Skills: a.Skills, AddSkills: a.AddSkills, RemoveSkills: a.RemoveSkills}
			return jsonResult(jc.Patch(ctx, caller(ctx), b.Skills, "/v1/bundles/{slug}", body, a.Slug))
		})
}

// registerBundleDelete wires skills.bundles.delete.
func registerBundleDelete(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "skills.bundles.delete",
		"Delete a skill bundle by slug. A bundle declared by a SkillBundle resource cannot be deleted here.",
		func(ctx context.Context, a bundleSlugArgs) (*sdk.CallToolResult, error) {
			if err := checkBundleSlug(a.Slug); err != nil {
				return toolError(err), nil
			}
			return jsonResult(jc.Delete(ctx, caller(ctx), b.Skills, "/v1/bundles/{slug}", nil, a.Slug))
		})
}

type bundleSkillRef struct {
	Marketplace string `json:"marketplace" jsonschema:"the Marketplace slug, from skills.list"`
	Path        string `json:"path" jsonschema:"the skill's path in the Marketplace, from skills.list"`
}

type bundleSlugArgs struct {
	Slug string `json:"slug" jsonschema:"the bundle slug"`
}

type createBundleArgs struct {
	Slug        string           `json:"slug" jsonschema:"the bundle slug: a lowercase DNS label"`
	Name        string           `json:"name" jsonschema:"the display name"`
	Description string           `json:"description,omitempty" jsonschema:"what the bundle is for (optional)"`
	Skills      []bundleSkillRef `json:"skills" jsonschema:"the skills in the bundle (at least one)"`
}

type updateBundleArgs struct {
	Slug         string            `json:"slug" jsonschema:"the bundle slug"`
	Name         *string           `json:"name,omitempty" jsonschema:"new display name (optional)"`
	Description  *string           `json:"description,omitempty" jsonschema:"new description (optional)"`
	Skills       *[]bundleSkillRef `json:"skills,omitempty" jsonschema:"replace the bundle's skills with this non-empty list (optional, not with add_skills or remove_skills)"`
	AddSkills    []bundleSkillRef  `json:"add_skills,omitempty" jsonschema:"skills to add (optional)"`
	RemoveSkills []bundleSkillRef  `json:"remove_skills,omitempty" jsonschema:"skills to remove (optional)"`
}

// updateBundleBody is the PATCH body. Unset fields are omitted.
type updateBundleBody struct {
	Name         *string           `json:"name,omitempty"`
	Description  *string           `json:"description,omitempty"`
	Skills       *[]bundleSkillRef `json:"skills,omitempty"`
	AddSkills    []bundleSkillRef  `json:"add_skills,omitempty"`
	RemoveSkills []bundleSkillRef  `json:"remove_skills,omitempty"`
}

type bundlesListArgs struct {
	Offset int `json:"offset,omitempty" jsonschema:"bundles to skip (optional)"`
	Limit  int `json:"limit,omitempty" jsonschema:"bundles to return, default 20, at most 100 (optional)"`
}

const (
	defaultBundleLimit = 20
	maxBundleLimit     = 100
)

// shapeBundleList turns the unpaged /v1/bundles body into one page of
// summaries without descriptions or skills, so a full page stays under the
// response cap however many bundles or skills exist.
func shapeBundleList(body json.RawMessage, offset, limit int) (json.RawMessage, error) {
	if offset < 0 || limit < 0 {
		return nil, errors.New("offset and limit must not be negative")
	}
	if limit == 0 {
		limit = defaultBundleLimit
	}
	if limit > maxBundleLimit {
		limit = maxBundleLimit
	}
	var resp struct {
		Bundles []struct {
			Slug   string            `json:"slug"`
			Name   string            `json:"name"`
			Source string            `json:"source"`
			Skills []json.RawMessage `json:"skills"`
		} `json:"bundles"`
		Failures json.RawMessage `json:"failures,omitempty"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("skills-service returned an unreadable bundle list: %w", err)
	}
	type summary struct {
		Slug       string `json:"slug"`
		Name       string `json:"name"`
		Source     string `json:"source"`
		SkillCount int    `json:"skill_count"`
	}
	total := len(resp.Bundles)
	start := min(offset, total)
	end := min(start+limit, total)
	page := make([]summary, 0, end-start)
	for _, b := range resp.Bundles[start:end] {
		page = append(page, summary{b.Slug, b.Name, b.Source, len(b.Skills)})
	}
	out := map[string]any{"bundles": page, "total": total, "offset": offset, "limit": limit}
	if len(resp.Failures) > 0 && string(resp.Failures) != "null" {
		out["failures"] = resp.Failures
	}
	return json.Marshal(out)
}
