package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/harnesses"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// SetRunAgentConfig records the winning session's digest, snapshot and membership together.
// A retry can replace the configuration up to the first recorded skill load.
func (r *PostgresRepository) SetRunAgentConfig(ctx context.Context, runID, digest string, skills json.RawMessage) error {
	save := func(ctx context.Context, _ pgx.Tx) error {
		var saved bool
		err := r.pool.QueryRow(ctx, `
			WITH winner AS (
				UPDATE runs SET agent_config=$1, skills=$2, updated_at=$3
				WHERE id=$4 AND NOT EXISTS (SELECT FROM run_skill_invocations WHERE run_id=$4)
				RETURNING id
			), cleared AS (
				DELETE FROM run_skill_attachments WHERE run_id IN (SELECT id FROM winner)
			)
			SELECT EXISTS (SELECT FROM winner)`,
			digest, skills, time.Now().UTC(), runID).Scan(&saved)
		if err != nil {
			return fmt.Errorf("set run agent config: %w", err)
		}
		if !saved || len(skills) == 0 {
			return nil
		}
		// Bundle validation rejects repeated references and ResolveRun includes
		// each bundle once. A shared skill has a row for each distinct bundle.
		_, err = r.pool.Exec(ctx, `
			INSERT INTO run_skill_attachments (run_id, bundle_slug, bundle_name, marketplace, path, name, commit_sha, delivered)
			SELECT $1, b->>'slug', COALESCE(b->>'name', ''),
			       COALESCE(ref->>'marketplace', ''), COALESCE(ref->>'path', ''),
			       COALESCE(s->>'name', ''), COALESCE(s->>'commit', ''),
			       COALESCE(s->>'name', '') <> '' AND COALESCE(s->>'commit', '') <> '' AND COALESCE(s->>'error', '') = ''
			FROM jsonb_array_elements(NULLIF($2::jsonb->'bundles', 'null')) b
			LEFT JOIN LATERAL jsonb_array_elements(NULLIF(b->'skills', 'null')) ref ON true
			LEFT JOIN jsonb_array_elements(NULLIF($2::jsonb->'skills', 'null')) s
			  ON s->>'marketplace' = ref->>'marketplace' AND s->>'path' = ref->>'path'`, runID, skills)
		if err != nil {
			return fmt.Errorf("record run skill attachments: %w", err)
		}
		return nil
	}
	// A run without skills needs just the first statement.
	if len(skills) == 0 {
		return save(ctx, nil)
	}
	return storage.WithTransaction(ctx, r.pool, save)
}

// Leave room for the run ID and PostgreSQL tuple overhead in the invocation key.
const maxSkillCallIDBytes = 2048

type skillLoadResult struct {
	ToolID   string `json:"tool_use_id"`
	ParentID string `json:"parent_tool_use_id"`
	IsError  *bool  `json:"is_error"`
	Load     struct {
		Name    string         `json:"name"`
		Harness AgentFramework `json:"harness"`
		Kind    string         `json:"kind"`
	} `json:"skill_load"`
}

func confirmedSkillLoad(e RunEvent) *skillLoadResult {
	if e.EventType != "tool_result" || !bytes.Contains(e.Payload, []byte(`"skill_load"`)) {
		return nil
	}
	var result skillLoadResult
	if json.Unmarshal(e.Payload, &result) != nil || result.IsError == nil || *result.IsError {
		return nil
	}
	// Oversized IDs cannot form a PostgreSQL index key. Keep the original event.
	if result.ToolID == "" || result.Load.Name == "" || len(result.ParentID)+len(result.ToolID) > maxSkillCallIDBytes {
		return nil
	}
	switch result.Load.Kind {
	case harnesses.SkillLoadNative:
		if result.Load.Harness == AgentFrameworkClaudeCode || result.Load.Harness == AgentFrameworkOpenCode {
			return &result
		}
	case harnesses.SkillLoadManifestRead, harnesses.SkillLoadManifestContent:
		if harnesses.Valid(string(result.Load.Harness)) {
			return &result
		}
	}
	return nil
}

// A shared skill has one attachment per bundle. A name that identifies several skills is ambiguous.
func (r *PostgresRepository) recordSkillInvocation(ctx context.Context, e RunEvent, seqNo int64, load *skillLoadResult) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO run_skill_invocations
			(run_id, parent_tool_use_id, tool_use_id, marketplace, path, created_at, harness, kind, sequence_no)
		SELECT $1, $2, $3, min(marketplace), min(path), $4, $5, $6, $7
		FROM run_skill_attachments
		WHERE run_id = $1 AND delivered AND name = $8
		HAVING count(DISTINCT (marketplace, path)) = 1
		ON CONFLICT (run_id, parent_tool_use_id, tool_use_id) DO NOTHING`,
		e.RunID, load.ParentID, load.ToolID, e.CreatedAt, load.Load.Harness, load.Load.Kind, seqNo, load.Load.Name)
	if err != nil {
		return fmt.Errorf("record skill invocation: %w", err)
	}
	return nil
}

// RunSkillsWithUsage retains the snapshot's order and fields. Only tracked, delivered skills get a count.
func (r *PostgresRepository) RunSkillsWithUsage(ctx context.Context, tenantID, runID string) (json.RawMessage, error) {
	var skills json.RawMessage
	err := r.pool.QueryRow(ctx, `
		WITH counts AS (
			SELECT a.marketplace, a.path, count(DISTINCT i.sequence_no) AS calls
			FROM run_skill_attachments a
			LEFT JOIN run_skill_invocations i USING (run_id, marketplace, path)
			WHERE a.run_id = $2 AND a.delivered
			GROUP BY a.marketplace, a.path
		)
		SELECT COALESCE(jsonb_set(r.skills, '{skills}', (
			SELECT jsonb_agg(CASE WHEN c.calls IS NULL THEN s.skill
			                      ELSE s.skill || jsonb_build_object('invocations', c.calls) END ORDER BY s.ord)
			FROM jsonb_array_elements(NULLIF(r.skills->'skills', 'null')) WITH ORDINALITY s(skill, ord)
			LEFT JOIN counts c ON c.marketplace = s.skill->>'marketplace' AND c.path = s.skill->>'path'
		)), r.skills)
		FROM runs r WHERE r.tenant_id = $1 AND r.id = $2`, tenantID, runID).Scan(&skills)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read run skill invocation counts: %w", err)
	}
	return skills, nil
}
