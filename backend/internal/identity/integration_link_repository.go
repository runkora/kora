package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Link methods, and the removal reasons a link event carries.
const (
	LinkMethodLink  = "link"
	LinkMethodEmail = "email"

	linkRemovedUnlinked           = "unlinked"
	linkRemovedReplaced           = "replaced"
	linkRemovedIntegrationRemoved = "integration_removed"
)

var (
	// ErrAccountAlreadyLinked is returned when another user holds the outside account.
	ErrAccountAlreadyLinked = errors.New("the outside account is linked to another user")
	// ErrLinkNotFound is returned when no link matches.
	ErrLinkNotFound = errors.New("integration account link not found")
	// ErrLinkRaced is returned when two links by one user ran at once.
	ErrLinkRaced = errors.New("another link by the same user is in progress")
)

// IntegrationLink relates one outside account to one kora user in an integration.
type IntegrationLink struct {
	TenantID            string
	Integration         string
	IntegrationUID      string
	Provider            string
	ExternalUserID      string
	ExternalDisplayName string
	UserID              string
	Method              string
	CreatedAt           time.Time
	// Roles are the user's roles from their last sign-in, and Member reports a
	// profile and a live session in the tenant. Only ByExternalID reads them.
	Roles  []string
	Member bool
}

// IntegrationRef names one declared integration and the resource it is now.
type IntegrationRef struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
	// EmailMatching reports whether rows with method email are in use.
	EmailMatching bool `json:"-"`
}

// IntegrationMember is a tenant member with their link in one integration.
// Method is empty for a member with none.
type IntegrationMember struct {
	ID                  string
	Email               string
	DisplayName         string
	ExternalDisplayName string
	Method              string
	LinkedAt            time.Time
}

// IntegrationMemberFilter narrows and pages the member list. State is
// "linked", "not_linked" or empty.
type IntegrationMemberFilter struct {
	Search string
	State  string
	Page   int
	Limit  int
}

// PostgresIntegrationLinkRepository stores integration_account_links. Every
// write publishes its link events in the same transaction.
type PostgresIntegrationLinkRepository struct {
	pool *storage.Pool
}

// NewPostgresIntegrationLinkRepository returns the link repository on pool.
func NewPostgresIntegrationLinkRepository(pool *storage.Pool) *PostgresIntegrationLinkRepository {
	return &PostgresIntegrationLinkRepository{pool: pool}
}

const linkColumns = `tenant_id, integration, integration_uid, provider, external_user_id, external_display_name, user_id, method, created_at`

func scanLink(row pgx.Row) (IntegrationLink, error) {
	var l IntegrationLink
	err := row.Scan(&l.TenantID, &l.Integration, &l.IntegrationUID, &l.Provider, &l.ExternalUserID,
		&l.ExternalDisplayName, &l.UserID, &l.Method, &l.CreatedAt)
	return l, err
}

func linkEvent(typ events.Type, l IntegrationLink, reason string) events.Event {
	return events.Event{
		Type: typ, Tenant: l.TenantID, Subject: "integration-links/" + l.Integration + "/" + l.ExternalUserID,
		Entity: events.IntegrationLinkPayload{
			Integration: l.Integration, Provider: l.Provider, ExternalUserID: l.ExternalUserID,
			ExternalDisplayName: l.ExternalDisplayName, UserID: l.UserID, Method: l.Method, Reason: reason,
		},
	}
}

// remove deletes the rows the WHERE clause selects and publishes a removed
// event for each. It returns how many it deleted.
func (r *PostgresIntegrationLinkRepository) remove(ctx context.Context, reason, where string, args ...any) (int, error) {
	rows, err := r.pool.Query(ctx, `DELETE FROM integration_account_links WHERE `+where+` RETURNING `+linkColumns, args...)
	if err != nil {
		return 0, fmt.Errorf("delete integration links: %w", err)
	}
	removed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (IntegrationLink, error) { return scanLink(row) })
	if err != nil {
		return 0, fmt.Errorf("read deleted integration links: %w", err)
	}
	for _, l := range removed {
		if err := events.Publish(ctx, r.pool, linkEvent(events.IntegrationLinkRemoved, l, reason)); err != nil {
			return 0, err
		}
	}
	return len(removed), nil
}

// removeEarlierResource deletes the rows of an integration that was declared
// before under the same name. Their keys would collide with the new rows.
func (r *PostgresIntegrationLinkRepository) removeEarlierResource(ctx context.Context, l IntegrationLink) error {
	_, err := r.remove(ctx, linkRemovedIntegrationRemoved,
		`tenant_id = $1 AND integration = $2 AND integration_uid <> $3`, l.TenantID, l.Integration, l.IntegrationUID)
	return err
}

func (r *PostgresIntegrationLinkRepository) insert(ctx context.Context, l IntegrationLink, onConflict string) (IntegrationLink, error) {
	stored, err := scanLink(r.pool.QueryRow(ctx, `
		INSERT INTO integration_account_links
			(tenant_id, integration, integration_uid, provider, external_user_id, external_display_name, user_id, method)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) `+onConflict+`
		RETURNING `+linkColumns,
		l.TenantID, l.Integration, l.IntegrationUID, l.Provider, l.ExternalUserID, l.ExternalDisplayName, l.UserID, l.Method))
	if err != nil {
		return IntegrationLink{}, err
	}
	return stored, events.Publish(ctx, r.pool, linkEvent(events.IntegrationLinkCreated, stored, ""))
}

// Link stores a sign-in link. It replaces the user's earlier row in the
// integration and an email match for the outside account. It returns
// ErrAccountAlreadyLinked when another user has linked the outside account.
func (r *PostgresIntegrationLinkRepository) Link(ctx context.Context, l IntegrationLink) (IntegrationLink, error) {
	l.Method = LinkMethodLink
	var stored IntegrationLink
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		if err := r.removeEarlierResource(ctx, l); err != nil {
			return err
		}
		held, err := scanLink(r.pool.QueryRow(ctx, `
			SELECT `+linkColumns+` FROM integration_account_links
			WHERE  tenant_id = $1 AND integration = $2 AND external_user_id = $3
			FOR UPDATE`, l.TenantID, l.Integration, l.ExternalUserID))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("read the outside account's link: %w", err)
		case held.Method == LinkMethodLink && held.UserID != l.UserID:
			return ErrAccountAlreadyLinked
		case held.Method == LinkMethodLink:
			// The same person signed in to the same account again.
			stored, err = scanLink(r.pool.QueryRow(ctx, `
				UPDATE integration_account_links SET external_display_name = $4, updated_at = now()
				WHERE  tenant_id = $1 AND integration = $2 AND external_user_id = $3
				RETURNING `+linkColumns, l.TenantID, l.Integration, l.ExternalUserID, l.ExternalDisplayName))
			if err != nil {
				return fmt.Errorf("refresh integration link: %w", err)
			}
			return nil
		}
		// Another user's link of the account is never removed here: the insert
		// then fails on the primary key.
		if _, err = r.remove(ctx, linkRemovedReplaced,
			`tenant_id = $1 AND integration = $2 AND (user_id = $3 OR (external_user_id = $4 AND method = 'email'))`,
			l.TenantID, l.Integration, l.UserID, l.ExternalUserID); err != nil {
			return err
		}
		stored, err = r.insert(ctx, l, "")
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "integration_account_links_pkey" {
				// Another user linked the account between the read and the insert.
				return ErrAccountAlreadyLinked
			}
			// The same user stored another row at the same moment.
			return ErrLinkRaced
		}
		if err != nil {
			return fmt.Errorf("insert integration link: %w", err)
		}
		return nil
	})
	return stored, err
}

// MatchByEmail stores an email match for the outside account when exactly one
// tenant member has the email and holds no other row in the integration. It
// returns the member's display name, and false when nothing was stored.
func (r *PostgresIntegrationLinkRepository) MatchByEmail(ctx context.Context, l IntegrationLink, email string) (IntegrationLink, string, bool, error) {
	l.Method = LinkMethodEmail
	var (
		stored      IntegrationLink
		displayName string
		matched     bool
	)
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		if err := r.removeEarlierResource(ctx, l); err != nil {
			return err
		}
		rows, err := r.pool.Query(ctx, `
			SELECT id, display_name FROM user_profiles
			WHERE  tenant_id = $1 AND email <> '' AND lower(email) = lower($2)
			LIMIT 2`, l.TenantID, email)
		if err != nil {
			return fmt.Errorf("find members by email: %w", err)
		}
		type member struct{ id, name string }
		members, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (member, error) {
			var m member
			return m, row.Scan(&m.id, &m.name)
		})
		if err != nil {
			return fmt.Errorf("read members by email: %w", err)
		}
		if len(members) != 1 {
			return nil
		}
		l.UserID, displayName = members[0].id, members[0].name
		// A conflict means the member or the outside account already has a row.
		stored, err = r.insert(ctx, l, "ON CONFLICT DO NOTHING")
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("insert email match: %w", err)
		}
		matched = true
		return nil
	})
	return stored, displayName, matched, err
}

// Unlink removes the user's sign-in link in the integration. It returns
// ErrLinkNotFound when the user has none.
func (r *PostgresIntegrationLinkRepository) Unlink(ctx context.Context, tenantID string, in IntegrationRef, userID string) error {
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		n, err := r.remove(ctx, linkRemovedUnlinked,
			`tenant_id = $1 AND integration = $2 AND integration_uid = $3 AND user_id = $4 AND method = 'link'`,
			tenantID, in.Name, in.UID, userID)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrLinkNotFound
		}
		return nil
	})
}

// Sweep removes the tenant's rows whose integration name and UID are not in
// keep. It returns how many it removed.
func (r *PostgresIntegrationLinkRepository) Sweep(ctx context.Context, tenantID string, keep []IntegrationRef) (int, error) {
	names, uids := refColumns(keep)
	var removed int
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		var err error
		removed, err = r.remove(ctx, linkRemovedIntegrationRemoved, `
			tenant_id = $1 AND NOT EXISTS (
				SELECT 1 FROM unnest($2::text[], $3::text[]) AS keep(name, uid)
				WHERE  keep.name = integration AND keep.uid = integration_uid)`,
			tenantID, names, uids)
		return err
	})
	return removed, err
}

// ListForUser returns the user's rows in every integration of the tenant.
func (r *PostgresIntegrationLinkRepository) ListForUser(ctx context.Context, tenantID, userID string) ([]IntegrationLink, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+linkColumns+` FROM integration_account_links WHERE tenant_id = $1 AND user_id = $2`, tenantID, userID)
	if err != nil {
		return nil, fmt.Errorf("list integration links: %w", err)
	}
	links, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (IntegrationLink, error) { return scanLink(row) })
	if err != nil {
		return nil, fmt.Errorf("read integration links: %w", err)
	}
	return links, nil
}

// ByExternalID returns the row of an outside account with its user's roles
// and membership, and the user's display name, or ErrLinkNotFound. The IdP
// asserts membership only at sign-in, so a member is a user with a profile and
// a live session and refresh token in the tenant, as a tenant switch requires.
func (r *PostgresIntegrationLinkRepository) ByExternalID(ctx context.Context, tenantID string, in IntegrationRef, externalUserID string) (IntegrationLink, string, error) {
	var (
		l    IntegrationLink
		name string
	)
	err := r.pool.QueryRow(ctx, `
		SELECT l.tenant_id, l.integration, l.integration_uid, l.provider, l.external_user_id, l.external_display_name,
		       l.user_id, l.method, l.created_at, COALESCE(u.display_name, ''), COALESCE(u.roles, '{}'),
		       u.id IS NOT NULL AND EXISTS (
		           SELECT 1 FROM identity_sessions s JOIN identity_refresh_tokens rt ON rt.session_id = s.id
		           WHERE  s.tenant_id = l.tenant_id AND s.principal_id = l.user_id AND s.revoked_at IS NULL
		             AND  rt.revoked_at IS NULL AND rt.expires_at > now())
		FROM   integration_account_links l
		LEFT JOIN user_profiles u ON u.tenant_id = l.tenant_id AND u.id = l.user_id
		WHERE  l.tenant_id = $1 AND l.integration = $2 AND l.integration_uid = $3 AND l.external_user_id = $4`,
		tenantID, in.Name, in.UID, externalUserID).Scan(&l.TenantID, &l.Integration, &l.IntegrationUID, &l.Provider,
		&l.ExternalUserID, &l.ExternalDisplayName, &l.UserID, &l.Method, &l.CreatedAt, &name, &l.Roles, &l.Member)
	if errors.Is(err, pgx.ErrNoRows) {
		return IntegrationLink{}, "", ErrLinkNotFound
	}
	if err != nil {
		return IntegrationLink{}, "", fmt.Errorf("read integration link: %w", err)
	}
	return l, name, nil
}

// Members returns a page of the tenant's members with their link in the
// integration, and how many members match the filter.
func (r *PostgresIntegrationLinkRepository) Members(ctx context.Context, tenantID string, in IntegrationRef, f IntegrationMemberFilter) ([]IntegrationMember, int, error) {
	const from = `
		FROM   user_profiles u
		LEFT JOIN integration_account_links l
		       ON l.tenant_id = u.tenant_id AND l.user_id = u.id AND l.integration = $2 AND l.integration_uid = $3
		      AND (l.method = 'link' OR $4)
		WHERE  u.tenant_id = $1
		  AND  ($5 = '' OR u.email ILIKE '%' || $5 || '%' OR u.display_name ILIKE '%' || $5 || '%')
		  AND  ($6 = '' OR ($6 = 'linked') = (l.user_id IS NOT NULL))`
	args := []any{tenantID, in.Name, in.UID, in.EmailMatching, f.Search, f.State}

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count integration members: %w", err)
	}
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.email, u.display_name, COALESCE(l.external_display_name, ''), COALESCE(l.method, ''),
		       COALESCE(l.created_at, 'epoch')`+from+`
		ORDER BY u.display_name ASC, u.id ASC
		LIMIT $7 OFFSET $8`, append(args, f.Limit, (f.Page-1)*f.Limit)...)
	if err != nil {
		return nil, 0, fmt.Errorf("list integration members: %w", err)
	}
	members, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (IntegrationMember, error) {
		var m IntegrationMember
		return m, row.Scan(&m.ID, &m.Email, &m.DisplayName, &m.ExternalDisplayName, &m.Method, &m.LinkedAt)
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read integration members: %w", err)
	}
	return members, total, nil
}

// Counts returns the number of tenant members, and for each integration in
// ins the number of members with a row in use.
func (r *PostgresIntegrationLinkRepository) Counts(ctx context.Context, tenantID string, ins []IntegrationRef) (int, map[string]int, error) {
	var members int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM user_profiles WHERE tenant_id = $1`, tenantID).Scan(&members); err != nil {
		return 0, nil, fmt.Errorf("count members: %w", err)
	}
	names, uids := refColumns(ins)
	emailMatching := make([]bool, len(ins))
	linked := make(map[string]int, len(ins))
	for i, in := range ins {
		emailMatching[i] = in.EmailMatching
		linked[in.Name] = 0
	}
	rows, err := r.pool.Query(ctx, `
		SELECT l.integration, count(*)
		FROM   integration_account_links l
		JOIN   unnest($2::text[], $3::text[], $4::bool[]) AS i(name, uid, email_matching)
		       ON i.name = l.integration AND i.uid = l.integration_uid
		JOIN   user_profiles u ON u.tenant_id = l.tenant_id AND u.id = l.user_id
		WHERE  l.tenant_id = $1 AND (l.method = 'link' OR i.email_matching)
		GROUP BY l.integration`, tenantID, names, uids, emailMatching)
	if err != nil {
		return 0, nil, fmt.Errorf("count integration links: %w", err)
	}
	var (
		name string
		n    int
	)
	if _, err := pgx.ForEachRow(rows, []any{&name, &n}, func() error { linked[name] = n; return nil }); err != nil {
		return 0, nil, fmt.Errorf("read integration link counts: %w", err)
	}
	return members, linked, nil
}

func refColumns(refs []IntegrationRef) (names, uids []string) {
	names, uids = make([]string, len(refs)), make([]string, len(refs))
	for i, ref := range refs {
		names[i], uids[i] = ref.Name, ref.UID
	}
	return names, uids
}
