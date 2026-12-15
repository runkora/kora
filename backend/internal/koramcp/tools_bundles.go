package koramcp

import (
	"context"
	"errors"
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
	addTool(srv, "skills.bundles.list",
		"List the tenant's skill bundles with their skills. A bundle is a named set of skills an agent can use.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/bundles", nil))
		})

	addTool(srv, "skills.bundles.get",
		"Read one skill bundle by slug: its name, description, source and skills.",
		func(ctx context.Context, a bundleSlugArgs) (*sdk.CallToolResult, error) {
			if err := checkBundleSlug(a.Slug); err != nil {
				return toolError(err), nil
			}
			return jsonResult(jc.Get(ctx, caller(ctx), b.Skills, "/v1/bundles/{slug}", nil, a.Slug))
		})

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
			if a.Skills == nil {
				a.Skills = []bundleSkillRef{}
			}
			return jsonResult(jc.Post(ctx, caller(ctx), b.Skills, "/v1/bundles", a))
		})

	addTool(srv, "skills.bundles.update",
		"Update a skill bundle by slug. Only the fields you supply change. skills replaces the whole list "+
			"(an empty list clears it); add_skills and remove_skills edit it and cannot be combined with skills. "+
			"A bundle declared by a SkillBundle resource cannot be changed here.",
		func(ctx context.Context, a updateBundleArgs) (*sdk.CallToolResult, error) {
			if err := checkBundleSlug(a.Slug); err != nil {
				return toolError(err), nil
			}
			if a.Skills != nil && (len(a.AddSkills) > 0 || len(a.RemoveSkills) > 0) {
				return toolError(errors.New("skills cannot be combined with add_skills or remove_skills")), nil
			}
			body := updateBundleBody{Name: a.Name, Description: a.Description, Skills: a.Skills, AddSkills: a.AddSkills, RemoveSkills: a.RemoveSkills}
			return jsonResult(jc.Patch(ctx, caller(ctx), b.Skills, "/v1/bundles/{slug}", body, a.Slug))
		})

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
	Skills      []bundleSkillRef `json:"skills,omitempty" jsonschema:"the skills in the bundle (optional)"`
}

type updateBundleArgs struct {
	Slug         string            `json:"slug" jsonschema:"the bundle slug"`
	Name         *string           `json:"name,omitempty" jsonschema:"new display name (optional)"`
	Description  *string           `json:"description,omitempty" jsonschema:"new description (optional)"`
	Skills       *[]bundleSkillRef `json:"skills,omitempty" jsonschema:"replace the bundle's skills with this list; an empty list clears it (optional, not with add_skills or remove_skills)"`
	AddSkills    []bundleSkillRef  `json:"add_skills,omitempty" jsonschema:"skills to add (optional)"`
	RemoveSkills []bundleSkillRef  `json:"remove_skills,omitempty" jsonschema:"skills to remove (optional)"`
}

// updateBundleBody is the PATCH body. Unset fields are omitted, and a non-nil
// pointer to an empty list is kept, so skills: [] clears the bundle.
type updateBundleBody struct {
	Name         *string           `json:"name,omitempty"`
	Description  *string           `json:"description,omitempty"`
	Skills       *[]bundleSkillRef `json:"skills,omitempty"`
	AddSkills    []bundleSkillRef  `json:"add_skills,omitempty"`
	RemoveSkills []bundleSkillRef  `json:"remove_skills,omitempty"`
}
