package agents

import (
	"context"
	"fmt"
)

// Put the scope on the source rows, before any grouping or selection. Attachments
// are unique per (run, bundle, marketplace, path). In a single skill view several
// bundles can describe the same call.
const usageMembersSQL = `
WITH visible AS (
 SELECT r.id, COALESCE(r.started_at,r.created_at) AS started, at.id AS agent_id
 FROM runs r JOIN agent_types at ON at.id = r.agent_type_id AND at.tenant_id = r.tenant_id
 WHERE r.tenant_id = $1 AND r.deleted_at IS NULL
   AND COALESCE(r.started_at,r.created_at) >= $2 AND COALESCE(r.started_at,r.created_at) < $3
`

// The selected subject is either a bundle (one row per member) or a skill
// (one row per bundle). Collapse the latter with max to avoid counting a load twice.
const usageSummarySQL = `
), members AS (
 SELECT v.*, a.run_id, a.bundle_slug, a.bundle_name, a.marketplace, a.path, a.name, a.commit_sha, a.delivered
 FROM visible v JOIN run_skill_attachments a ON a.run_id = v.id
 WHERE ($4 <> '' AND a.bundle_slug = $4)
    -- The hash selects the bounded index key. Compare the full path for identity.
    OR ($4 = '' AND a.marketplace = $5 AND md5(a.path) = md5($6) AND a.path = $6)
), loads AS (
 SELECT i.run_id, i.marketplace, i.path, count(*) AS calls, max(i.created_at) AS latest
 FROM run_skill_invocations i
 WHERE EXISTS (SELECT FROM members m WHERE m.id = i.run_id AND m.marketplace = i.marketplace AND m.path = i.path)
 GROUP BY i.run_id, i.marketplace, i.path
), activity AS (
 SELECT m.*, m.marketplace || '/' || m.path AS skill_key, COALESCE(l.calls,0) AS calls, l.latest
 FROM members m LEFT JOIN loads l USING (run_id, marketplace, path)
), per_run AS (
 SELECT id, started, agent_id,
        CASE WHEN $4 = '' THEN max(calls) ELSE sum(calls) END AS calls,
        bool_or(calls > 1) AS repeated, bool_or(delivered) AS delivered, max(latest) AS latest
 FROM activity GROUP BY id, started, agent_id
), breakdown AS (
 SELECT CASE WHEN $4 = '' THEN bundle_slug ELSE skill_key END AS key,
        COALESCE((array_agg(NULLIF(CASE WHEN $4 = '' THEN bundle_name ELSE name END,'')
                   ORDER BY started DESC, id DESC)
                   FILTER (WHERE NULLIF(CASE WHEN $4 = '' THEN bundle_name ELSE name END,'') IS NOT NULL))[1],
                 max(CASE WHEN $4 = '' THEN bundle_slug ELSE path END)) AS name,
        count(*) AS attached, count(*) FILTER (WHERE calls > 0) AS used, sum(calls) AS calls, max(latest) AS latest
 FROM activity WHERE marketplace <> '' GROUP BY 1
), agents AS (
 SELECT p.agent_id AS key, at.name, count(*) AS attached, count(*) FILTER (WHERE calls > 0) AS used,
        sum(calls) AS calls, max(latest) AS latest
 FROM per_run p JOIN agent_types at ON at.id = p.agent_id GROUP BY p.agent_id, at.name
), times AS (
 SELECT date_bin($7::interval,started,$2) AS bucket,
        count(*) AS attached, count(*) FILTER (WHERE calls > 0) AS used
 FROM per_run GROUP BY 1
), matched AS (
 SELECT p.*, at.name AS agent, at.slug AS agent_slug, COALESCE(NULLIF(r.summary,''),r.id) AS title
 FROM per_run p JOIN agent_types at ON at.id = p.agent_id JOIN runs r ON r.id = p.id
 WHERE (COALESCE(cardinality($8::text[]),0)=0 OR p.agent_id=ANY($8))
   AND (COALESCE(cardinality($9::text[]),0)=0 OR p.id IN
     (SELECT id FROM activity WHERE calls>0 AND skill_key=ANY($9)))
   AND (COALESCE(cardinality($10::text[]),0)=0 OR p.id IN
     (SELECT id FROM activity WHERE bundle_slug=ANY($10)))
   AND (COALESCE(cardinality($11::text[]),0)=0
     OR p.calls=0 AND 'none'=ANY($11)
     OR p.calls=1 AND 'one'=ANY($11)
     OR p.calls>1 AND 'multiple'=ANY($11)
     OR p.repeated AND 'repeated'=ANY($11)
     OR p.calls>0 AND 'used'=ANY($11)
     OR p.calls=0 AND p.delivered AND 'unused'=ANY($11)
     OR NOT p.delivered AND 'undelivered'=ANY($11))
   -- Bundle history searches the run ID. Skill history also accepts an agent or title.
   AND ($12='' OR strpos(lower(p.id),lower($12))>0 OR
     ($4='' AND (strpos(lower(at.name),lower($12))>0 OR strpos(lower(r.summary),lower($12))>0)))
), page AS (
 SELECT *, row_number() OVER (ORDER BY
   CASE WHEN $13 AND $14 THEN calls END ASC,
   CASE WHEN $13 AND NOT $14 THEN calls END DESC,
   CASE WHEN NOT $13 AND $14 THEN started END ASC,
   started DESC, id DESC) AS position
 FROM matched ORDER BY position
 LIMIT $15 OFFSET $16
), details AS (
 SELECT a.id,
        COALESCE(jsonb_agg(jsonb_build_object('key',a.skill_key, 'name',a.name,'count',a.calls)
            ORDER BY a.calls DESC,a.skill_key) FILTER (WHERE a.calls>0 AND $4<>''),'[]') AS skills,
        array_agg(DISTINCT COALESCE(NULLIF(a.bundle_name,''),a.bundle_slug)) AS bundles,
        max(COALESCE(NULLIF(a.name,''),a.path)) FILTER (WHERE $4='') AS name,
        max(a.marketplace) FILTER (WHERE $4='') AS marketplace,
        max(a.commit_sha) FILTER (WHERE $4='' AND a.delivered) AS commit
 FROM activity a JOIN page p ON p.id=a.id GROUP BY a.id
)
SELECT count(*), count(*) FILTER (WHERE calls>0), COALESCE(sum(calls),0), max(latest),
       count(*) FILTER (WHERE calls=1), count(*) FILTER (WHERE repeated),
       (SELECT count(*) FROM matched),
       (SELECT COALESCE(jsonb_agg(agents ORDER BY attached DESC,key),'[]') FROM agents),
       (SELECT COALESCE(jsonb_agg(breakdown ORDER BY attached DESC,key),'[]') FROM breakdown),
       (SELECT jsonb_agg(jsonb_build_object('at',(extract(epoch FROM t)*1000)::bigint,
          'attached',COALESCE(attached,0),'used',COALESCE(used,0)) ORDER BY t)
        FROM generate_series($2::timestamptz,$3::timestamptz,$7::interval) t
        LEFT JOIN times ON times.bucket=t WHERE t<$3),
       (SELECT COALESCE(jsonb_agg(to_jsonb(d) || jsonb_build_object('agent',p.agent,'agent_slug',p.agent_slug,
             'title',p.title,'calls',p.calls,'at',(extract(epoch FROM p.started)*1000)::bigint)
             ORDER BY p.position),'[]')
        FROM page p JOIN details d ON d.id=p.id)
FROM per_run`

// ReadSkillUsage reads the totals and the requested page in one database snapshot.
func (r *PostgresRepository) ReadSkillUsage(ctx context.Context, tenantID string, scope RunScope, q SkillUsageQuery) (SkillUsage, error) {
	args := []any{tenantID, q.Start, q.End, q.Bundle, q.Marketplace, q.Path, q.Bucket,
		q.Agents, q.Skills, q.Bundles, q.Calls, q.Search, q.ByCalls, q.Ascending, skillUsagePageSize, int64(q.Page) * skillUsagePageSize}
	query, args := appendScope(usageMembersSQL, args, scope)
	out := SkillUsage{Skills: []usageGroup{}, Bundles: []usageGroup{}}
	groups := &out.Skills
	if q.Bundle == "" {
		groups = &out.Bundles
	}
	err := r.pool.QueryRow(ctx, query+usageSummarySQL, args...).Scan(
		&out.Total.Attached, &out.Total.Used, &out.Total.Calls, &out.Total.Latest, &out.Single, &out.Repeats, &out.Matches,
		&out.Agents, groups, &out.Buckets, &out.Runs)
	if err != nil {
		return SkillUsage{}, fmt.Errorf("read skill usage: %w", err)
	}
	return out, nil
}
