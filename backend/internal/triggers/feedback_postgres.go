package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// ─── Integration feedback (docs/adr/2026-12-05-integration-feedback.md) ──────

// SetDeliveryFeedback stores a delivery's origin, due at once, with the runs a fast worker already
// recorded for it, and supersedes its group's older origins, or this one when a newer one replaced it.
func (r *postgresRepository) SetDeliveryFeedback(ctx context.Context, tenantID, deliveryID string, f deliveryFeedback) error {
	doc, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode delivery feedback: %w", err)
	}
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE trigger_deliveries SET feedback_due_at = now(), feedback = $3::jsonb || jsonb_build_object('runs', COALESCE((
			    SELECT jsonb_object_agg(dr.run_id, COALESCE((
			        SELECT (s.feedback->'runs'->dr.run_id) - 'started' FROM trigger_deliveries s
			        JOIN trigger_delivery_runs sr ON sr.delivery_id = s.id
			        WHERE sr.tenant_id = $1 AND sr.run_id = dr.run_id AND sr.status = 'dispatched' AND (s.feedback->'runs') ? dr.run_id
			        LIMIT 1
			    ), jsonb_strip_nulls(jsonb_build_object('state', 'pending', 'agent', NULLIF(t.agent_slug, ''))))
			        || (CASE WHEN dr.status = 'dispatched' THEN '{"started": true}' ELSE '{}' END)::jsonb)
			    FROM trigger_delivery_runs dr LEFT JOIN triggers t ON t.id = dr.trigger_id
			    WHERE dr.tenant_id = $1 AND dr.delivery_id = $2 AND dr.status IN ('dispatched', 'joined') AND dr.run_id IS NOT NULL
			), '{}'))
			WHERE tenant_id = $1 AND id = $2
		`, tenantID, deliveryID, doc); err != nil {
			return fmt.Errorf("store delivery feedback: %w", err)
		}
		if f.Supersede == "" {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE trigger_deliveries d
			SET feedback = d.feedback || '{"superseded": true}', feedback_due_at = now()
			FROM (VALUES ($2::text, $5::text, $6::boolean)) AS n (id, ord, replaces)
			WHERE d.tenant_id = $1 AND d.feedback ? 'supersede' AND d.feedback->>'supersede' = $3
			  AND d.feedback->>'integration' = $4 AND NOT d.feedback ? 'superseded' AND (
			      (n.replaces AND d.id <> n.id AND COALESCE(d.feedback->>'order', '') < n.ord)
			      OR (d.id = n.id AND EXISTS (
			          SELECT 1 FROM trigger_deliveries o
			          WHERE o.tenant_id = $1 AND o.feedback ? 'supersede' AND o.feedback->>'supersede' = $3
			            AND o.feedback->>'integration' = $4 AND (o.feedback->>'replaces')::boolean
			            AND o.feedback->>'order' > n.ord)))
		`, tenantID, deliveryID, f.Supersede, f.Integration, f.Order, f.Replaces); err != nil {
			return fmt.Errorf("supersede delivery feedback: %w", err)
		}
		return nil
	})
}

// MarkRunFeedback writes the run's view on the deliveries that started or
// joined it, and makes due each one whose view changed.
func (r *postgresRepository) MarkRunFeedback(ctx context.Context, tenantID, runID, deliveryID string, e runEntry, turn turnChange) error {
	if _, err := r.pool.Exec(ctx, `
		WITH holders AS (
			SELECT id, feedback->'runs'->$2 AS old FROM trigger_deliveries
			WHERE tenant_id = $1 AND feedback IS NOT NULL AND (id = $3 OR id IN (
				SELECT delivery_id FROM trigger_delivery_runs
				WHERE tenant_id = $1 AND run_id = $2 AND status IN ('dispatched', 'joined')
			))
		), next AS (
			SELECT id, old, jsonb_strip_nulls(jsonb_build_object(
				'agent', $4::text, 'state', $5::text, 'started_at', NULLIF($6::text, ''),
				'started', CASE WHEN id = $3 OR (old->>'started')::boolean THEN true END,
				'outcome', CASE WHEN $7::boolean THEN NULL WHEN $8::text <> '' THEN $8::text ELSE old->>'outcome' END
			)) AS entry FROM holders
		)
		UPDATE trigger_deliveries d
		SET feedback = jsonb_set(d.feedback, '{runs}', COALESCE(d.feedback->'runs', '{}') || jsonb_build_object($2::text, n.entry)),
		    feedback_due_at = now()
		FROM next n
		WHERE d.id = n.id AND n.old IS DISTINCT FROM n.entry
	`, tenantID, runID, deliveryID, e.Agent, e.State, e.StartedAt, turn.Clear, string(turn.Set)); err != nil {
		return fmt.Errorf("mark run feedback: %w", err)
	}
	return nil
}

// SeedRunFeedback gives a delivery with feedback a run it has no view of
// yet: the view the delivery that started the run holds, or a queued view of agent.
func (r *postgresRepository) SeedRunFeedback(ctx context.Context, tenantID, deliveryID, runID, agent string, started bool) error {
	if _, err := r.pool.Exec(ctx, `
		UPDATE trigger_deliveries d
		SET feedback = jsonb_set(d.feedback, '{runs}', COALESCE(d.feedback->'runs', '{}') || jsonb_build_object($3::text,
		        COALESCE((
		            SELECT (s.feedback->'runs'->$3) - 'started' FROM trigger_deliveries s
		            JOIN trigger_delivery_runs dr ON dr.delivery_id = s.id
		            WHERE dr.tenant_id = $1 AND dr.run_id = $3 AND dr.status = 'dispatched' AND (s.feedback->'runs') ? $3
		            LIMIT 1
		        ), jsonb_strip_nulls(jsonb_build_object('state', 'pending', 'agent', NULLIF($5::text, '')))) || (CASE WHEN $4::boolean THEN '{"started": true}' ELSE '{}' END)::jsonb)),
		    feedback_due_at = now()
		WHERE d.tenant_id = $1 AND d.id = $2 AND d.feedback IS NOT NULL AND NOT (COALESCE(d.feedback->'runs', '{}') ? $3)
	`, tenantID, deliveryID, runID, started, agent); err != nil {
		return fmt.Errorf("seed run feedback: %w", err)
	}
	return nil
}

// DueFeedback returns up to limit deliveries whose feedback is due.
func (r *postgresRepository) DueFeedback(ctx context.Context, limit int) ([]feedbackOrigin, error) {
	return queryList(ctx, r.pool, "due feedback", func(row pgx.Row) (*feedbackOrigin, error) {
		var o feedbackOrigin
		var doc []byte
		if err := row.Scan(&o.DeliveryID, &o.TenantID, &doc, &o.DueAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(doc, &o.Feedback); err != nil {
			return nil, fmt.Errorf("decode delivery feedback: %w", err)
		}
		return &o, nil
	}, `
		SELECT id, tenant_id, feedback, feedback_due_at FROM trigger_deliveries
		WHERE feedback_due_at <= now() ORDER BY feedback_due_at LIMIT $1
	`, limit)
}

// RecordFeedback stores a render's state and next attempt, keeping the delivery
// due after a run change. A failure records one event per streak of one reason.
func (r *postgresRepository) RecordFeedback(ctx context.Context, w feedbackWrite) error {
	state, err := json.Marshal(w.State)
	if err != nil {
		return fmt.Errorf("encode feedback state: %w", err)
	}
	failed := w.Origin.Feedback.Failed
	switch {
	case w.Reason != "":
		failed = w.Reason
	case w.RetryAt == nil:
		failed = ""
	}
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE trigger_deliveries
			SET feedback = (jsonb_set(feedback, '{state}', $2) - 'failed') || jsonb_strip_nulls(jsonb_build_object('failed', NULLIF($5::text, ''))),
			    feedback_due_at = CASE WHEN feedback_due_at IS NOT DISTINCT FROM $3 THEN $4 ELSE feedback_due_at END
			WHERE id = $1 AND feedback IS NOT NULL
		`, w.Origin.DeliveryID, state, w.Origin.DueAt, w.RetryAt, failed); err != nil {
			return fmt.Errorf("record feedback: %w", err)
		}
		if w.Reason == "" || w.Reason == w.Origin.Feedback.Failed {
			return nil
		}
		return events.Publish(ctx, r.pool, events.Event{
			Type: events.FeedbackWrite, Tenant: w.Origin.TenantID, Subject: "deliveries/" + w.Origin.DeliveryID,
			Entity: events.FeedbackWritePayload{
				Integration: w.Origin.Feedback.Integration, Provider: w.Provider, DeliveryID: w.Origin.DeliveryID, Reason: w.Reason,
			},
		})
	})
}

// PressTarget returns the run a press names on a delivery with feedback of the
// tenant's integration with its state, and the delivery and trigger that started the run.
// found is false for a delivery of another integration or tenant.
func (r *postgresRepository) PressTarget(ctx context.Context, tenantID, integration, deliveryID, runID string) (pressTarget, bool, error) {
	var t pressTarget
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(d.feedback->'runs'->$4->>'agent', ''), COALESCE(d.feedback->'runs'->$4->>'state', ''),
		       COALESCE(dr.delivery_id, ''), COALESCE(dr.trigger_id, '')
		FROM trigger_deliveries d
		LEFT JOIN LATERAL (
			SELECT delivery_id, trigger_id FROM trigger_delivery_runs
			WHERE tenant_id = $1 AND run_id = $4 AND status = 'dispatched'
			ORDER BY created_at LIMIT 1
		) dr ON true
		WHERE d.tenant_id = $1 AND d.id = $2 AND d.feedback->>'integration' = $3
	`, tenantID, deliveryID, integration, runID).Scan(&t.Agent, &t.State, &t.DeliveryID, &t.TriggerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return pressTarget{}, false, nil
	}
	if err != nil {
		return pressTarget{}, false, fmt.Errorf("get press target: %w", err)
	}
	return t, true, nil
}

// RecordFeedbackAction records a press. The claims in ctx, when set, are the
// presser's and make them the event's actor.
func (r *postgresRepository) RecordFeedbackAction(ctx context.Context, tenantID, agent string, press events.FeedbackActionPayload) error {
	return events.Publish(ctx, r.pool, events.Event{
		Type: events.FeedbackAction, Tenant: tenantID, Subject: "deliveries/" + press.DeliveryID, RunID: press.RunID, Agent: agent, Entity: press,
	})
}
