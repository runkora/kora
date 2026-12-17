package inferencegw

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// CommitmentCeiling is an additional monthly cap on newly authorized work.
// Amounts are integral micro-USD. A configured maximum must cover the entire
// connector attempt, including any provider SDK retries.
type CommitmentCeiling struct {
	TenantID      string           `yaml:"tenantID"`
	MonthlyMicros int64            `yaml:"monthlyMicros"`
	Deployments   []AttemptMaximum `yaml:"deployments"`
}
type AttemptMaximum struct {
	Provider      ProviderName `yaml:"provider"`
	ModelID       string       `yaml:"modelID"`
	MaximumMicros int64        `yaml:"maximumMicros"`
}
type tenantCeiling struct {
	limit   int64
	maximum map[pmKey]int64
}
type commitmentLedger struct {
	db      *storage.Pool
	tenants map[string]tenantCeiling
}

func (s *Service) ConfigureCommitments(db *storage.Pool, settings []CommitmentCeiling) error {
	if len(settings) == 0 {
		return nil
	}
	if db == nil {
		return errors.New("missing commitment ledger")
	}
	tenants := make(map[string]tenantCeiling, len(settings))
	for _, v := range settings {
		if strings.TrimSpace(v.TenantID) == "" || v.TenantID != strings.TrimSpace(v.TenantID) || v.MonthlyMicros <= 0 || tenants[v.TenantID].limit != 0 || len(v.Deployments) == 0 {
			return errors.New("invalid or duplicate tenant commitment ceiling")
		}
		c := tenantCeiling{limit: v.MonthlyMicros, maximum: make(map[pmKey]int64)}
		for _, m := range v.Deployments {
			key := pmKey{m.Provider, m.ModelID}
			if !m.Provider.Valid() || strings.TrimSpace(m.ModelID) == "" || m.MaximumMicros <= 0 || m.MaximumMicros > v.MonthlyMicros || c.maximum[key] != 0 {
				return fmt.Errorf("invalid or duplicate commitment maximum for %s/%s", m.Provider, m.ModelID)
			}
			c.maximum[key] = m.MaximumMicros
		}
		tenants[v.TenantID] = c
	}
	s.commitments = &commitmentLedger{db: db, tenants: tenants}
	return nil
}

type commitmentContextKey struct{}

// The attempt loop is serial. Only the chosen attempt crosses over to the
// usage writer. Earlier ambiguous attempts remain charged independently.
type admission struct {
	principal principal
	ceiling   tenantCeiling
	bound     *requestBound
	id        string
	maximum   int64
}

// requestBound is the size of a generation request, the client's output limit
// per choice and the choice count. A value below one counts as absent.
type requestBound struct {
	bytes   int64
	output  int64
	choices int64
}

type requestBoundContextKey struct{}

// withRequestBound records the bound of a decoded generation request for the
// admission the service creates.
func withRequestBound(ctx context.Context, bytes int, output, choices int64) context.Context {
	return context.WithValue(ctx, requestBoundContextKey{}, &requestBound{bytes: int64(bytes), output: output, choices: choices})
}

func (s *Service) withAdmission(ctx context.Context, p principal) context.Context {
	if s.commitments == nil {
		return ctx
	}
	bound, _ := ctx.Value(requestBoundContextKey{}).(*requestBound)
	return context.WithValue(ctx, commitmentContextKey{}, &admission{principal: p, ceiling: s.commitments.tenants[p.TenantID], bound: bound})
}

func (l *commitmentLedger) hold(ctx context.Context, a *admission, key pmKey, amount int64) error {
	if amount <= 0 || amount > a.ceiling.limit {
		return ErrBudgetExceeded
	}
	id := uuid.NewString()
	err := storage.WithTransaction(ctx, l.db, func(ctx context.Context, tx pgx.Tx) error {
		var period time.Time
		err := tx.QueryRow(ctx, `INSERT INTO inference_commitment_balances (tenant_id,period,committed_micros)
 VALUES ($1,date_trunc('month',now() AT TIME ZONE 'UTC')::date,$2)
 ON CONFLICT (tenant_id,period) DO UPDATE
 SET committed_micros=inference_commitment_balances.committed_micros+EXCLUDED.committed_micros
 WHERE inference_commitment_balances.committed_micros <= $3
 RETURNING period`, a.principal.TenantID, amount, a.ceiling.limit-amount).Scan(&period)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBudgetExceeded
		}
		if err != nil {
			return fmt.Errorf("reserve tenant balance: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO inference_commitments (id,tenant_id,period,principal_id,provider,model_id,maximum_micros)
 VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, a.principal.TenantID, period, a.principal.PrincipalID, key.provider, key.modelID, amount)
		if err != nil {
			return fmt.Errorf("record inference commitment: %w", err)
		}
		return nil
	})
	if err == nil {
		a.id, a.maximum = id, amount
	}
	return err
}

// Only the transaction changing NULL to a cost can change the balance. The
// admission month remains authoritative even if the stream crossed midnight.
func (l *commitmentLedger) settle(ctx context.Context, id string, cost int64) error {
	_, err := l.db.Exec(ctx, `WITH settled AS (
 UPDATE inference_commitments SET settled_micros=$2
 WHERE id=$1 AND settled_micros IS NULL
 RETURNING tenant_id,period,maximum_micros,settled_micros
 )
 UPDATE inference_commitment_balances b
 SET committed_micros=b.committed_micros-s.maximum_micros+s.settled_micros
 FROM settled s WHERE b.tenant_id=s.tenant_id AND b.period=s.period`, id, cost)
	if err != nil {
		return fmt.Errorf("settle inference commitment: %w", err)
	}
	return nil
}

var (
	errCommitmentUnavailable = errors.New("inference commitment unavailable")
	errUnboundedTarget       = fmt.Errorf("%w: deployment has no price or maximum", errCommitmentUnavailable)
	errUnboundedOutput       = fmt.Errorf("%w: request and deployment have no output limit", errCommitmentUnavailable)
	// The client message names the ceiling. No provider was called.
	errCommitmentReached = fmt.Errorf("%w: the tenant's monthly inference commitment has been reached", ErrBudgetExceeded)
)

// worstCaseMicros is the most one attempt can cost, and never less than the
// certified maximum. Every token covers at least one byte, and input bytes are
// priced at the higher of the input and cache write rates.
func worstCaseMicros(p resolvedPricing, b requestBound, documentedOutput, maximum int64) (int64, error) {
	output := b.output
	if output <= 0 {
		output = documentedOutput
	}
	if output <= 0 {
		return 0, errUnboundedOutput
	}
	// Each choice can reach the output limit. The product saturates.
	choices := max(b.choices, 1)
	in, out := int(b.bytes), int(min(output, math.MaxInt64/choices)*choices)
	micros := math.Ceil(max(p.estimatedCostUSD(in, out, 0, 0), p.estimatedCostUSD(0, out, 0, in)) * 1e6)
	if micros >= math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return max(int64(micros), maximum), nil
}

func (s *Service) reserveAttempt(ctx context.Context, target RouteTarget) error {
	a, _ := ctx.Value(commitmentContextKey{}).(*admission)
	if a == nil || a.principal.TenantID == "" || a.principal.PrincipalID == "" {
		return errCommitmentUnavailable
	}
	if a.ceiling.limit == 0 {
		return nil
	}
	a.id = ""
	key := pmKey{target.Provider, target.ModelID}
	maximum := a.ceiling.maximum[key]
	pricing := s.resolvePricing(key.provider, key.modelID)
	if maximum == 0 || pricing.priceUnknown {
		return errUnboundedTarget
	}
	if a.bound != nil {
		var err error
		if maximum, err = worstCaseMicros(pricing, *a.bound, s.router.documentedOutput(target), maximum); err != nil {
			return err
		}
	}
	if err := s.commitments.hold(ctx, a, key, maximum); err != nil {
		if errors.Is(err, ErrBudgetExceeded) {
			return errCommitmentReached
		}
		s.logger.Error(ctx, "inference commitment failed", logging.Field{Key: "error", Value: err.Error()})
		return errCommitmentUnavailable
	}
	return nil
}

func (s *Service) settleAttempt(ctx context.Context, cost int64) {
	a, _ := ctx.Value(commitmentContextKey{}).(*admission)
	if a == nil || a.id == "" {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.commitments.settle(writeCtx, a.id, cost); err != nil {
		s.logger.Error(writeCtx, "inference commitment retained", logging.Field{Key: "error", Value: err.Error()})
		return
	}
	if cost > a.maximum {
		s.logger.Error(writeCtx, "inference settlement exceeded certified maximum",
			logging.Field{Key: "commitment_id", Value: a.id},
			logging.Field{Key: "maximum_micros", Value: a.maximum},
			logging.Field{Key: "settled_micros", Value: cost})
	}
}

func (s *Service) settleMetered(ctx context.Context, rec InferenceUsageRecord) {
	if s.commitments == nil || rec.Status != UsageStatusSuccess || rec.PriceUnknown || rec.EstimatedCostUSD < 0 || ctx.Err() != nil {
		return
	}
	// An absent usage object decodes to all zeros. Only priced token buckets
	// prove that a free response was metered.
	if max(rec.PromptTokens, rec.CompletionTokens, rec.CacheReadInputTokens, rec.CacheCreationInputTokens) <= 0 ||
		min(rec.PromptTokens, rec.CompletionTokens, rec.CacheReadInputTokens, rec.CacheCreationInputTokens) < 0 {
		return
	}
	micros := math.Ceil(rec.EstimatedCostUSD * 1e6)
	if micros < math.MaxInt64 {
		s.settleAttempt(ctx, int64(micros))
	}
}

func dispatchAttempt[T any](ctx context.Context, s *Service, c ProviderConnector, target RouteTarget, fn func(ProviderConnector, RouteTarget) (T, error)) (T, error) {
	if s.commitments == nil {
		return fn(c, target)
	}
	if err := s.reserveAttempt(ctx, target); err != nil {
		var zero T
		return zero, err
	}
	if ctx.Err() != nil {
		var zero T
		s.settleAttempt(ctx, 0)
		return zero, ctx.Err()
	}
	result, err := fn(c, target)
	if ce, ok := errors.AsType[*ConnectorError](err); ok && ce.BeforeDispatch {
		s.settleAttempt(ctx, 0)
	}
	return result, err
}
