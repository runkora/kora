package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// ─── Integration feedback (docs/adr/2026-12-05-integration-feedback.md) ──────

func scanFeedbackOrigin(row pgx.Row) (*feedbackOrigin, error) {
	var o feedbackOrigin
	var kind string
	var origin, desired, reported []byte
	if err := row.Scan(&o.Origin.ID, &o.TenantID, &o.DeliveryID, &o.Integration, &o.Provider, &kind, &o.Origin.Subject,
		&origin, &desired, &reported, &o.Attempts, &o.CreatedAt); err != nil {
		return nil, err
	}
	o.Origin.Kind = integrations.OriginKind(kind)
	if err := json.Unmarshal(origin, &o.Origin); err != nil {
		return nil, fmt.Errorf("decode feedback origin: %w", err)
	}
	var err error
	if o.Desired, err = decodeOriginState(desired); err != nil {
		return nil, err
	}
	if o.Reported, err = decodeOriginState(reported); err != nil {
		return nil, err
	}
	return &o, nil
}

func decodeOriginState(b []byte) (*integrations.OriginState, error) {
	if b == nil {
		return nil, nil
	}
	var s integrations.OriginState
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("decode feedback state: %w", err)
	}
	return &s, nil
}

func (r *postgresRepository) InsertFeedbackOrigin(ctx context.Context, o *feedbackOrigin) error {
	origin, err := json.Marshal(o.Origin)
	if err != nil {
		return fmt.Errorf("encode feedback origin: %w", err)
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO trigger_feedback_origins (id, tenant_id, delivery_id, integration, provider, kind, subject, origin)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, o.Origin.ID, o.TenantID, o.DeliveryID, o.Integration, o.Provider, string(o.Origin.Kind), o.Origin.Subject, origin); err != nil {
		return fmt.Errorf("insert feedback origin: %w", err)
	}
	return nil
}

// RunFeedbackOrigins returns the ids of a run's origins: the delivery that
// started it, deliveries with a dispatched or joined row for it, and the
// reaction origins a coalescing window folded into one of them. A fold is a
// superseded row whose delivery has a coalescing key for the trigger, so a
// fire the replace overflow mode displaced is never one.
func (r *postgresRepository) RunFeedbackOrigins(ctx context.Context, tenantID, runID, deliveryID, triggerID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		WITH RECURSIVE chain (delivery_id, trigger_id, folded) AS (
			SELECT delivery_id, trigger_id, false FROM (
				SELECT delivery_id, trigger_id FROM trigger_delivery_runs
				WHERE tenant_id = $1 AND run_id = $2 AND status IN ('dispatched', 'joined')
				UNION
				SELECT id, $4::text FROM trigger_deliveries WHERE tenant_id = $1 AND id = $3
			) heads
			UNION
			SELECT dr.delivery_id, dr.trigger_id, true
			FROM trigger_delivery_runs dr
			JOIN chain c ON dr.superseded_by = c.delivery_id AND dr.trigger_id = c.trigger_id
			WHERE dr.tenant_id = $1 AND dr.status = 'superseded'
			  AND EXISTS (SELECT 1 FROM trigger_delivery_keys k WHERE k.delivery_id = dr.delivery_id AND k.trigger_id = dr.trigger_id)
		)
		SELECT DISTINCT o.id FROM trigger_feedback_origins o
		JOIN chain c ON o.delivery_id = c.delivery_id
		WHERE o.tenant_id = $1 AND (NOT c.folded OR o.kind = 'reaction')
	`, tenantID, runID, deliveryID, triggerID)
	if err != nil {
		return nil, fmt.Errorf("list run feedback origins: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("scan run feedback origins: %w", err)
	}
	return ids, nil
}

// FeedbackOriginID returns the id of a delivery's origin. found is false for a
// delivery that stored none.
func (r *postgresRepository) FeedbackOriginID(ctx context.Context, deliveryID string) (id string, found bool, err error) {
	err = r.pool.QueryRow(ctx, `SELECT id FROM trigger_feedback_origins WHERE delivery_id = $1`, deliveryID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get feedback origin: %w", err)
	}
	return id, true, nil
}

// UpdateFeedbackState applies apply to the origin's unsent state, or its last
// sent one, under a row lock. A changed state becomes the unsent one, and a
// scheduled one is due now unless a write or a retry already holds it later.
func (r *postgresRepository) UpdateFeedbackState(ctx context.Context, id string, apply func(*integrations.OriginState) (changed, schedule bool)) error {
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		var desired, reported []byte
		err := tx.QueryRow(ctx, `SELECT desired, reported FROM trigger_feedback_origins WHERE id = $1 FOR UPDATE`, id).Scan(&desired, &reported)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock feedback origin: %w", err)
		}
		current := desired
		if current == nil {
			current = reported
		}
		state, err := decodeOriginState(current)
		if err != nil {
			return err
		}
		if state == nil {
			state = &integrations.OriginState{}
		}
		changed, schedule := apply(state)
		if !changed {
			return nil
		}
		next, err := json.Marshal(state)
		if err != nil {
			return fmt.Errorf("encode feedback state: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE trigger_feedback_origins
			SET desired = $2, due_at = CASE WHEN $3::boolean THEN GREATEST(due_at, now()) ELSE due_at END, updated_at = now()
			WHERE id = $1
		`, id, next, schedule); err != nil {
			return fmt.Errorf("update feedback state: %w", err)
		}
		return nil
	})
}

// ClaimFeedbackOrigins takes up to limit due origins and holds each for lease,
// so one origin has one write at a time. A state that arrives during the write
// stays unsent and the write's record schedules it.
//
// The due ids are read once, as an array. Joined as a subquery, a nested loop
// plan reruns it for each row, and SKIP LOCKED then passes over the rows this
// statement already claimed and claims more than limit.
func (r *postgresRepository) ClaimFeedbackOrigins(ctx context.Context, limit int, lease time.Duration) ([]feedbackOrigin, error) {
	return queryList(ctx, r.pool, "feedback origins", scanFeedbackOrigin, `
		UPDATE trigger_feedback_origins o
		SET due_at = now() + $2::float8 * interval '1 second', updated_at = now()
		WHERE o.id = ANY(ARRAY(
			SELECT id FROM trigger_feedback_origins
			WHERE due_at <= now() AND desired IS NOT NULL
			ORDER BY due_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)) AND o.due_at <= now()
		RETURNING o.id, o.tenant_id, o.delivery_id, o.integration, o.provider, o.kind, o.subject, o.origin, o.desired, o.reported, o.attempts, o.created_at
	`, limit, lease.Seconds())
}

// ThreadRunMessages returns the run message keys and ids that the other
// origins of o's thread recorded in Created.
func (r *postgresRepository) ThreadRunMessages(ctx context.Context, o feedbackOrigin) (map[string]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT e.key, e.value
		FROM trigger_feedback_origins t, jsonb_each_text(COALESCE(t.origin->'created', '{}'::jsonb)) e
		WHERE t.tenant_id = $1 AND t.integration = $2 AND t.origin->>'thread' = $3 AND t.id <> $4
		  AND starts_with(e.key, $5)
	`, o.TenantID, o.Integration, o.Origin.Thread, o.Origin.ID, integrations.CreatedMessagePrefix)
	if err != nil {
		return nil, fmt.Errorf("query thread run messages: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, id string
		if err := rows.Scan(&key, &id); err != nil {
			return nil, fmt.Errorf("scan thread run message: %w", err)
		}
		out[key] = id
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read thread run messages: %w", err)
	}
	return out, nil
}

// RecordFeedbackWrite stores the ids a write created and its result, with one
// write event per run. A sent state stops being the unsent one only when no
// newer state replaced it during the write.
func (r *postgresRepository) RecordFeedbackWrite(ctx context.Context, w feedbackWrite) error {
	origin, err := json.Marshal(w.Origin.Origin)
	if err != nil {
		return fmt.Errorf("encode feedback origin: %w", err)
	}
	sent, err := json.Marshal(w.Origin.Desired)
	if err != nil {
		return fmt.Errorf("encode feedback state: %w", err)
	}
	sql := `
		UPDATE trigger_feedback_origins
		SET origin = $2, reported = $3::jsonb, attempts = 0,
		    desired = CASE WHEN desired = $3::jsonb THEN NULL ELSE desired END,
		    due_at = CASE WHEN desired IS NULL OR desired = $3::jsonb THEN NULL ELSE now() END, updated_at = now()
		WHERE id = $1`
	args := []any{w.Origin.Origin.ID, origin, sent}
	switch {
	case w.RetryAt != nil:
		sql = `UPDATE trigger_feedback_origins SET origin = $2, attempts = attempts + 1, due_at = $3, updated_at = now() WHERE id = $1`
		args = []any{w.Origin.Origin.ID, origin, *w.RetryAt}
	case w.Outcome == feedbackFailed:
		sql = `
			UPDATE trigger_feedback_origins
			SET origin = $2, attempts = 0,
			    due_at = CASE WHEN desired IS NULL OR desired = $3::jsonb THEN NULL ELSE now() END, updated_at = now()
			WHERE id = $1`
	}
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			return fmt.Errorf("record feedback write: %w", err)
		}
		publish := func(run integrations.RunState, target, outcome, reason string) error {
			return events.Publish(ctx, r.pool, events.Event{
				Type: events.FeedbackWrite, Tenant: w.Origin.TenantID, Subject: "deliveries/" + w.Origin.DeliveryID,
				RunID: run.RunID, Agent: run.Agent,
				Entity: events.FeedbackWritePayload{
					ID: w.Origin.Origin.ID, Integration: w.Origin.Integration, Provider: w.Origin.Provider,
					DeliveryID: w.Origin.DeliveryID, RunID: run.RunID, Target: target, Outcome: outcome, Reason: reason,
				},
			})
		}
		for _, run := range w.Runs {
			if err := publish(run, w.Target, w.Outcome, w.Reason); err != nil {
				return err
			}
		}
		for _, run := range w.Messages {
			if err := publish(run, feedbackTargetMessage, feedbackWritten, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// DropFeedbackWrite discards an origin's unsent state, for an integration with
// feedback off.
func (r *postgresRepository) DropFeedbackWrite(ctx context.Context, id string) error {
	if _, err := r.pool.Exec(ctx, `
		UPDATE trigger_feedback_origins SET desired = NULL, due_at = NULL, attempts = 0, updated_at = now() WHERE id = $1
	`, id); err != nil {
		return fmt.Errorf("drop feedback write: %w", err)
	}
	return nil
}

// SupersedeFeedbackOrigins marks the given agents superseded by sha on every
// older check origin of o's subject on another commit with a run of one of
// them, and schedules it.
func (r *postgresRepository) SupersedeFeedbackOrigins(ctx context.Context, o feedbackOrigin, agents []string, sha string) error {
	if _, err := r.pool.Exec(ctx, `
		WITH older AS (
			SELECT id, COALESCE(desired, reported) AS state,
			       ARRAY(
			           SELECT DISTINCT run->>'agent' FROM jsonb_array_elements(COALESCE(desired, reported)->'runs') run
			           WHERE run->>'agent' = ANY($7)
			             AND NOT COALESCE(COALESCE(desired, reported)->'superseded_agents', '[]') ? (run->>'agent')
			       ) AS agents
			FROM trigger_feedback_origins
			WHERE tenant_id = $1 AND integration = $2 AND subject = $3 AND kind = 'check'
			  AND id <> $4 AND created_at < $5
			  AND origin->'fields'->>'head_sha' IS DISTINCT FROM $6::text
			FOR UPDATE
		)
		UPDATE trigger_feedback_origins o
		SET desired = older.state
		        || jsonb_build_object('superseded_by', $6::text,
		               'superseded_agents', COALESCE(older.state->'superseded_agents', '[]') || to_jsonb(older.agents)),
		    due_at = GREATEST(o.due_at, now()), updated_at = now()
		FROM older
		WHERE o.id = older.id AND cardinality(older.agents) > 0
	`, o.TenantID, o.Integration, o.Origin.Subject, o.Origin.ID, o.CreatedAt, sha, agents); err != nil {
		return fmt.Errorf("supersede feedback origins: %w", err)
	}
	return nil
}

// FeedbackOrigin returns the tenant's origin with id, or nil when it has none.
func (r *postgresRepository) FeedbackOrigin(ctx context.Context, tenantID, id string) (*feedbackOrigin, error) {
	o, err := scanFeedbackOrigin(r.pool.QueryRow(ctx, `
		SELECT id, tenant_id, delivery_id, integration, provider, kind, subject, origin, desired, reported, attempts, created_at
		FROM trigger_feedback_origins WHERE tenant_id = $1 AND id = $2
	`, tenantID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get feedback origin: %w", err)
	}
	return o, nil
}

// FeedbackSuiteOwned reports whether a check origin of the tenant's
// integration created a check run in the check suite.
func (r *postgresRepository) FeedbackSuiteOwned(ctx context.Context, tenantID, integration, suite string) (bool, error) {
	var owned bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM trigger_feedback_origins
			WHERE tenant_id = $1 AND integration = $2 AND kind = 'check' AND origin->'created'->>$4 = $3
		)
	`, tenantID, integration, suite, integrations.CreatedCheckSuite).Scan(&owned); err != nil {
		return false, fmt.Errorf("find feedback check suite: %w", err)
	}
	return owned, nil
}

// RunDispatch returns the delivery and the trigger that started a run of the
// tenant. found is false for a run no trigger started.
func (r *postgresRepository) RunDispatch(ctx context.Context, tenantID, runID string) (deliveryID, triggerID string, found bool, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT delivery_id, trigger_id FROM trigger_delivery_runs
		WHERE tenant_id = $1 AND run_id = $2 AND status = 'dispatched'
		ORDER BY created_at LIMIT 1
	`, tenantID, runID).Scan(&deliveryID, &triggerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("get run dispatch: %w", err)
	}
	return deliveryID, triggerID, true, nil
}

// RecordFeedbackAction records a press. The claims in ctx, when set, are the
// presser's and make them the event's actor.
func (r *postgresRepository) RecordFeedbackAction(ctx context.Context, a feedbackAction) error {
	return events.Publish(ctx, r.pool, events.Event{
		Type: events.FeedbackAction, Tenant: a.TenantID, Subject: "deliveries/" + a.DeliveryID, RunID: a.RunID, Agent: a.Agent,
		Entity: events.FeedbackActionPayload{
			Integration: a.Integration, DeliveryID: a.DeliveryID, RunID: a.RunID, Action: string(a.Action),
			ExternalUserID: a.ExternalUserID, UserID: a.UserID, Outcome: a.Outcome,
		},
	})
}

// ─── Feedback follower cursor ────────────────────────────────────────────────

// feedbackCursor is the follower's position in the event log, in its own table.
type feedbackCursor struct{ pool *storage.Pool }

func (c feedbackCursor) EventCursor(ctx context.Context) (int64, error) {
	var seq int64
	err := c.pool.QueryRow(ctx, `SELECT last_seq FROM trigger_feedback_cursor`).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read feedback cursor: %w", err)
	}
	return seq, nil
}

func (c feedbackCursor) AdvanceEventCursor(ctx context.Context, seq int64) error {
	if _, err := c.pool.Exec(ctx, `
		INSERT INTO trigger_feedback_cursor (id, last_seq) VALUES (TRUE, $1)
		ON CONFLICT (id) DO UPDATE SET last_seq = GREATEST(trigger_feedback_cursor.last_seq, EXCLUDED.last_seq)
	`, seq); err != nil {
		return fmt.Errorf("advance feedback cursor: %w", err)
	}
	return nil
}

// FeedbackCursor is the feedback follower's position in the event log.
func (r *postgresRepository) FeedbackCursor() EventCursorStore { return feedbackCursor{pool: r.pool} }
