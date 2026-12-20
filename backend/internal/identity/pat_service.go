package identity

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	policyclient "github.com/runkora/kora/backend/internal/platform/clients/policy"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// CreatePAT issues a new Personal Access Token for the authenticated user.
// The requested scopes are validated against the user's current effective scopes.
// A corresponding policy grant is created as part of PAT issuance, but this is
// not atomic with PAT persistence; if a later step fails, cleanup is best-effort.
// The raw JWT is returned exactly once in CreatePATResponse.Token — prefixed
// with "kora_" for visual identification. Only the SHA-256 hash is persisted.
func (s *Service) CreatePAT(ctx context.Context, tenantID, userID string, userClaims *PlatformClaims, req CreatePATRequest) (*CreatePATResponse, error) {
	ctx, span := s.tracer.Start(ctx, "identity.CreatePAT",
		trace.WithAttributes(
			observability.PrincipalIDKey.String(userID),
			observability.PATNameKey.String(req.Name),
		),
	)
	defer span.End()

	if err := requirePerson(span, userClaims); err != nil {
		return nil, err
	}

	if len(req.Scopes) == 0 {
		return nil, ErrPATScopesRequired
	}

	if err := s.validateScopesAgainstUser(ctx, userClaims, req.Scopes); err != nil {
		return nil, err
	}

	ttlDays := req.ExpiresInDays
	if ttlDays == 0 {
		ttlDays = s.cfg.Token.PATDefaultTTLDays
	}

	id := uuid.NewString()
	jti := uuid.NewString()
	now := time.Now().UTC()
	ttl := time.Duration(ttlDays) * 24 * time.Hour
	expiresAt := now.Add(ttl)

	principal := &Principal{
		ID:             userID,
		Type:           token.PrincipalTypePAT,
		TenantID:       tenantID,
		IdentitySource: IdentitySourcePlatform,
	}

	rawJWT, err := s.signToken(principal, jti, "", id, now, ttl)
	if err != nil {
		observability.RecordFailure(span, err, ErrPATSigningFailed)
		return nil, fmt.Errorf("sign PAT: %w", err)
	}

	// Create the policy grant for this PAT. The grant ID is stored on the PAT
	// record so it can be deleted on revocation or scope update.
	//
	// Known limitation: grant creation happens before PAT persistence. If the PAT
	// persist fails and the subsequent grant cleanup also fails, the grant becomes
	// orphaned. This is an acceptable trade-off: an orphaned grant (no matching
	// PAT row) is inert — the PAT JWT was never issued to the caller, so no token
	// exists that could exercise the grant. The policy dashboard may show a stale
	// entry until the next cleanup cycle.
	grantID, err := s.policyClient.CreateGrant(ctx, tenantID, string(token.PrincipalTypePAT), id, req.Scopes, nil, false)
	if err != nil {
		observability.RecordFailure(span, err, errSpanGrantCreationFailed)
		return nil, fmt.Errorf("create PAT grant: %w", err)
	}

	pat := &PAT{
		ID:        id,
		TenantID:  tenantID,
		UserID:    userID,
		Name:      req.Name,
		JTI:       jti,
		Scopes:    req.Scopes,
		GrantID:   &grantID,
		ExpiresAt: expiresAt,
		CreatedAt: now,
	}
	if err := s.pats.CreatePAT(ctx, pat, hashToken(rawJWT)); err != nil {
		// Grant was created but PAT persist failed — attempt cleanup.
		if delErr := s.policyClient.DeleteGrant(ctx, grantID); delErr != nil {
			span.RecordError(delErr)
			s.logger.Error(ctx, "PAT persist failed and grant cleanup failed",
				logging.Field{Key: "pat.id", Value: id},
				logging.Field{Key: "grant_id", Value: grantID},
				logging.Field{Key: "error", Value: delErr.Error()},
			)
		}
		observability.RecordFailure(span, err, ErrPATPersistFailed)
		return nil, fmt.Errorf("persist PAT: %w", err)
	}

	span.SetAttributes(
		observability.PATIDKey.String(id),
		observability.TokenJTIKey.String(jti),
		observability.PATTTLDaysKey.Int64(int64(ttlDays)),
	)
	span.SetStatus(codes.Ok, "PAT created")

	s.logger.Info(ctx, "PAT created",
		logging.Field{Key: "pat.id", Value: id},
		logging.Field{Key: "tenant_id", Value: tenantID},
		logging.Field{Key: "user_id", Value: userID},
	)

	return &CreatePATResponse{
		ID:        id,
		Name:      req.Name,
		Token:     PatTokenPrefix + rawJWT,
		Scopes:    req.Scopes,
		ExpiresAt: expiresAt.Format(time.RFC3339),
		CreatedAt: now.Format(time.RFC3339),
	}, nil
}

// ListPATs returns all non-expired PATs for the given user, including revoked ones.
func (s *Service) ListPATs(ctx context.Context, tenantID, userID string) (*ListPATsResponse, error) {
	ctx, span := s.tracer.Start(ctx, "identity.ListPATs",
		trace.WithAttributes(
			observability.PrincipalIDKey.String(userID),
		),
	)
	defer span.End()

	pats, err := s.pats.ListByUser(ctx, tenantID, userID)
	if err != nil {
		observability.RecordFailure(span, err, ErrPATListFailed)
		return nil, fmt.Errorf("list PATs: %w", err)
	}

	summaries := make([]PATSummary, 0, len(pats))
	for _, p := range pats {
		scopes := p.Scopes
		if scopes == nil {
			// Defensive: JSONB DEFAULT '[]' prevents NULL in new rows, but rows
			// created before the migration may have a NULL scopes column.
			scopes = []string{}
		}
		var revokedAt *string
		if p.RevokedAt != nil {
			s := p.RevokedAt.Format(time.RFC3339)
			revokedAt = &s
		}
		summaries = append(summaries, PATSummary{
			Revision:  p.revision(),
			ID:        p.ID,
			Name:      p.Name,
			Scopes:    scopes,
			ExpiresAt: p.ExpiresAt.Format(time.RFC3339),
			CreatedAt: p.CreatedAt.Format(time.RFC3339),
			RevokedAt: revokedAt,
		})
	}

	span.SetStatus(codes.Ok, "PATs listed")
	return &ListPATsResponse{Tokens: summaries}, nil
}

// requirePerson refuses a PAT write from anyone but a HUMAN principal. A PAT
// minted by an agent or a service would be a long-lived credential it holds.
func requirePerson(span trace.Span, claims *PlatformClaims) error {
	if claims.Kora.PrincipalType != token.PrincipalTypeHuman {
		observability.RecordFailure(span, ErrPATPrincipalType, ErrPATPrincipalType)
		return ErrPATPrincipalType
	}
	return nil
}

// A replacement holds the key row lock during publication. Limit how long a
// policy call can delay a concurrent revocation.
const patGrantPublishTimeout = 3 * time.Second

// A lost or unreadable response may follow a successful grant publication.
func grantPublicationUncertain(err error) bool {
	var transport net.Error
	return errors.As(err, &transport) || errors.Is(err, context.Canceled) || errors.Is(err, httpclient.ErrDecodeBody)
}

// UpdatePATScopes replaces the scope set on an existing PAT.
// The new scopes must be a subset of the calling user's current effective scopes.
// The PAT must belong to the calling user — returns ErrPATNotFound otherwise.
func (s *Service) UpdatePATScopes(ctx context.Context, tenantID, userID, patID string, userClaims *PlatformClaims, req UpdatePATScopesRequest) error {
	ctx, span := s.tracer.Start(ctx, "identity.UpdatePATScopes",
		trace.WithAttributes(
			observability.PrincipalIDKey.String(userID),
			observability.PATIDKey.String(patID),
		),
	)
	defer span.End()

	if err := requirePerson(span, userClaims); err != nil {
		return err
	}

	if len(req.Scopes) == 0 {
		return ErrPATScopesRequired
	}

	pat, err := s.pats.GetByID(ctx, tenantID, userID, patID)
	if err != nil {
		observability.RecordFailure(span, err, ErrPATNotFound)
		return fmt.Errorf("get PAT: %w", err)
	}

	if req.ExpectedRevision != nil && *req.ExpectedRevision != pat.revision() {
		return ErrPATChanged
	}
	err = s.validateScopesAgainstUser(ctx, userClaims, req.Scopes)
	if err != nil {
		return err
	}

	// Policy indexes grants by PAT ID. Only the writer holding the current
	// revision may publish a replacement, even briefly.
	var newGrantID string
	createGrant := func(ctx context.Context) (string, error) {
		publishCtx, cancel := context.WithTimeout(ctx, patGrantPublishTimeout)
		defer cancel()
		id, createErr := s.policyClient.CreateGrant(publishCtx, tenantID, string(token.PrincipalTypePAT), patID, req.Scopes, nil, false)
		if createErr != nil {
			observability.RecordFailure(span, createErr, errSpanCreateNewGrantFailed)
			if grantPublicationUncertain(createErr) {
				return "", fmt.Errorf("%w: %w", ErrPATGrantUnconfirmed, createErr)
			}
			return "", fmt.Errorf("create new PAT grant: %w", createErr)
		}
		if id == "" {
			return "", ErrPATGrantUnconfirmed
		}
		newGrantID = id
		return id, nil
	}
	err = s.pats.UpdateScopes(ctx, tenantID, userID, patID, pat.revision(), req.Scopes, createGrant)
	if err != nil {
		observability.RecordFailure(span, err, ErrPATUpdateFailed)
		if newGrantID == "" {
			return fmt.Errorf("update PAT scopes: %w", err)
		}
		cleanupErr := s.cleanupPATGrant(ctx, patID, newGrantID)
		return errors.Join(fmt.Errorf("%w: save PAT scopes: %w", ErrPATGrantUnconfirmed, err), cleanupErr)
	}
	if pat.GrantID != nil {
		if err = s.cleanupPATGrant(ctx, patID, *pat.GrantID); err != nil {
			return err
		}
	}

	span.SetStatus(codes.Ok, "PAT scopes updated")
	s.logger.Info(ctx, "PAT scopes updated",
		logging.Field{Key: "pat.id", Value: patID},
		logging.Field{Key: "tenant_id", Value: tenantID},
		logging.Field{Key: "user_id", Value: userID},
	)
	return nil
}

// RevokePAT revokes a PAT by ID, scoped to the owning user.
// Returns ErrPATNotFound if the PAT does not exist or belongs to a different user.
func (s *Service) RevokePAT(ctx context.Context, tenantID, userID, patID string) error {
	ctx, span := s.tracer.Start(ctx, "identity.RevokePAT",
		trace.WithAttributes(
			observability.PrincipalIDKey.String(userID),
			observability.PATIDKey.String(patID),
		),
	)
	defer span.End()

	now := time.Now().UTC()
	pat, err := s.pats.Revoke(ctx, tenantID, userID, patID, now)
	if err != nil {
		observability.RecordFailure(span, err, ErrPATRevokeFailed)
		return fmt.Errorf("revoke PAT: %w", err)
	}

	// Add JTI to the Redis blocklist for fast rejection on in-flight requests.
	remaining := pat.ExpiresAt.Sub(now)
	if remaining > 0 {
		if err := s.blocklist.BlockJTI(ctx, pat.JTI, remaining); err != nil {
			s.logger.Error(ctx, "failed to blocklist revoked PAT JTI",
				logging.Field{Key: "pat.id", Value: patID},
				logging.Field{Key: "jti", Value: pat.JTI},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
	}

	// Cascade to delegations this PAT minted: a PAT is the person's credential,
	// so revoking it must revoke the delegated authority it spawned
	// (delegated-agent-identity ADR, Decision 3). Tombstone those issuances and
	// blocklist their JTIs for the delegation TTL so already-released tokens are
	// rejected before natural expiry. Best-effort: a failure here does not fail
	// the PAT revocation, whose own JTI is already blocklisted above.
	if jtis, delErr := s.delegations.RevokeByPAT(ctx, patID, now); delErr != nil {
		s.logger.Error(ctx, "failed to revoke delegations minted by revoked PAT",
			logging.Field{Key: "pat.id", Value: patID},
			logging.Field{Key: "error", Value: delErr.Error()},
		)
	} else {
		for _, jti := range jtis {
			if err := s.blocklist.BlockJTI(ctx, jti, s.delegationTokenTTL()); err != nil {
				s.logger.Error(ctx, "failed to blocklist delegation JTI on PAT revocation",
					logging.Field{Key: "pat.id", Value: patID},
					logging.Field{Key: "jti", Value: jti},
					logging.Field{Key: "error", Value: err.Error()},
				)
			}
		}
	}

	if pat.GrantID != nil {
		// Grant removal is best effort after revocation.
		_ = s.cleanupPATGrant(ctx, patID, *pat.GrantID)
	}

	span.SetStatus(codes.Ok, "PAT revoked")
	s.logger.Info(ctx, "PAT revoked",
		logging.Field{Key: "pat.id", Value: patID},
		logging.Field{Key: "tenant_id", Value: tenantID},
		logging.Field{Key: "user_id", Value: userID},
	)
	return nil
}

// The policy client bounds the request. Finish cleanup even if the caller
// disconnects, since a leftover grant can still contribute permissions.
func (s *Service) cleanupPATGrant(ctx context.Context, patID, grantID string) error {
	ctx = context.WithoutCancel(ctx)
	if err := s.policyClient.DeleteGrant(ctx, grantID); err != nil && !errors.Is(err, policyclient.ErrGrantNotFound) {
		observability.RecordFailure(trace.SpanFromContext(ctx), err, ErrPATGrantCleanup)
		s.logger.Error(ctx, "failed to clean up PAT grant",
			logging.Field{Key: "pat.id", Value: patID},
			logging.Field{Key: "grant_id", Value: grantID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return fmt.Errorf("%w: %w", ErrPATGrantCleanup, err)
	}
	return nil
}

// validateScopesAgainstUser checks that every requested scope is covered by the
// user's current effective scopes (bundle-consistent, not IdP-consistent).
// Coverage uses the same prefix-match semantics as scope_covers in authz.rego:
// a coarse scope like inference:anthropic:use covers the finer
// inference:anthropic:claude-sonnet-4-6:use, so a PAT can always be scoped
// narrower than the holder's grant without being rejected here. The same bundle
// checks implied permissions. ErrGrantRequirements rejects a missing dependency
// without disclosing its name.
func (s *Service) validateScopesAgainstUser(ctx context.Context, claims *PlatformClaims, requested []string) error {
	effective, err := s.policyEval.Scopes(ctx, policy.ScopesInput{Claims: claims, GrantScopes: requested})
	if errors.Is(err, policy.ErrGrantRequirements) {
		return &ErrPATScopesForbiddenError{}
	}
	if err != nil {
		return fmt.Errorf("resolve effective scopes: %w", err)
	}

	covers := policy.ScopeCoverage(effective)
	var forbidden []string
	for _, sc := range requested {
		if !covers(sc) {
			forbidden = append(forbidden, sc)
		}
	}
	if len(forbidden) > 0 {
		return &ErrPATScopesForbiddenError{Scopes: forbidden}
	}
	return nil
}
