package identity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// linkFixture is a tenant with three members and one declared integration.
type linkFixture struct {
	raw    *pgxpool.Pool
	repo   *PostgresIntegrationLinkRepository
	tenant string
	in     IntegrationRef
	// dana and kim are members. sam shares an email with nobody else.
	dana, kim, sam string
}

func newLinkFixture(t *testing.T) linkFixture {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run identity Postgres integration tests")
	}
	ctx := context.Background()
	raw, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := raw.Ping(ctx); err != nil {
		raw.Close()
		t.Skipf("database unreachable: %v", err)
	}
	f := linkFixture{
		raw: raw, repo: NewPostgresIntegrationLinkRepository(storage.NewPool(raw)),
		tenant: "test-" + uuid.NewString(), in: IntegrationRef{Name: "slack-engineering", UID: "uid-1"},
		dana: "usr-dana", kim: "usr-kim", sam: "usr-sam",
	}
	t.Cleanup(func() {
		for _, table := range []string{"integration_account_links", "user_profiles", "event_outbox", "events"} {
			_, _ = raw.Exec(ctx, `DELETE FROM `+table+` WHERE tenant_id = $1`, f.tenant)
		}
		raw.Close()
	})
	profiles := NewPostgresUserProfileRepository(storage.NewPool(raw))
	for id, p := range map[string][2]string{
		f.dana: {"Dana.Lee@example.org", "Dana Lee"}, f.kim: {"kim.wells@example.org", "Kim Wells"}, f.sam: {"sam@example.org", "Sam Ito"},
	} {
		if err := profiles.Upsert(ctx, UserProfile{ID: id, TenantID: f.tenant, Email: p[0], DisplayName: p[1], Roles: []string{}, UpdatedAt: time.Now()}); err != nil {
			t.Fatalf("seed profile %s: %v", id, err)
		}
	}
	return f
}

func (f linkFixture) link(userID, externalID, name string) IntegrationLink {
	return IntegrationLink{
		TenantID: f.tenant, Integration: f.in.Name, IntegrationUID: f.in.UID, Provider: "slack",
		ExternalUserID: externalID, ExternalDisplayName: name, UserID: userID,
	}
}

// linkEvents returns the tenant's link events in the order they were recorded,
// as "<type suffix> <external id> <user> <method> <reason>".
func (f linkFixture) linkEvents(t *testing.T) []string {
	t.Helper()
	rows, err := f.raw.Query(context.Background(), `SELECT envelope FROM event_outbox WHERE tenant_id = $1 ORDER BY id`, f.tenant)
	if err != nil {
		t.Fatalf("read outbox: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatalf("scan outbox: %v", err)
		}
		var env struct {
			Type events.Type `json:"type"`
			Data struct {
				Entity events.IntegrationLinkPayload `json:"entity"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		kind := "created"
		if env.Type == events.IntegrationLinkRemoved {
			kind = "removed"
		}
		e := env.Data.Entity
		out = append(out, kind+" "+e.ExternalUserID+" "+e.UserID+" "+e.Method+" "+e.Reason)
	}
	return out
}

func wantEvents(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPostgres_IntegrationLinks_LinkReplaceConflictUnlink(t *testing.T) {
	f := newLinkFixture(t)
	ctx := context.Background()

	first, err := f.repo.Link(ctx, f.link(f.dana, "U1", "dana"))
	if err != nil || first.Method != LinkMethodLink || first.CreatedAt.IsZero() {
		t.Fatalf("Link = %+v, %v", first, err)
	}
	// The same person signing in to the same account again records nothing.
	again, err := f.repo.Link(ctx, f.link(f.dana, "U1", "dana-renamed"))
	if err != nil || again.ExternalDisplayName != "dana-renamed" || !again.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("second Link of the same account = %+v, %v", again, err)
	}
	// Another person cannot take a linked account, and nothing changes.
	if _, err := f.repo.Link(ctx, f.link(f.kim, "U1", "dana")); !errors.Is(err, ErrAccountAlreadyLinked) {
		t.Fatalf("Link of a held account = %v, want ErrAccountAlreadyLinked", err)
	}
	if got, _ := f.repo.ListForUser(ctx, f.tenant, f.kim); len(got) != 0 {
		t.Errorf("kim's rows after a refused link = %+v, want none", got)
	}
	// A second account replaces the person's first.
	if _, err := f.repo.Link(ctx, f.link(f.dana, "U2", "dana-two")); err != nil {
		t.Fatalf("Link of a second account: %v", err)
	}
	got, err := f.repo.ListForUser(ctx, f.tenant, f.dana)
	if err != nil || len(got) != 1 || got[0].ExternalUserID != "U2" {
		t.Fatalf("dana's rows = %+v, %v, want only U2", got, err)
	}
	// U1 is free again.
	if _, err := f.repo.Link(ctx, f.link(f.kim, "U1", "kim")); err != nil {
		t.Fatalf("Link of the released account: %v", err)
	}

	if err := f.repo.Unlink(ctx, f.tenant, f.in, f.dana); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if err := f.repo.Unlink(ctx, f.tenant, f.in, f.dana); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("second Unlink = %v, want ErrLinkNotFound", err)
	}
	// A row of an earlier resource is not the caller's link.
	if err := f.repo.Unlink(ctx, f.tenant, IntegrationRef{Name: f.in.Name, UID: "uid-2"}, f.kim); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("Unlink under another UID = %v, want ErrLinkNotFound", err)
	}

	wantEvents(t, f.linkEvents(t),
		"created U1 usr-dana link ",
		"removed U1 usr-dana link replaced",
		"created U2 usr-dana link ",
		"created U1 usr-kim link ",
		"removed U2 usr-dana link unlinked",
	)
}

func TestPostgres_IntegrationLinks_ConcurrentLinkOfOneAccount(t *testing.T) {
	f := newLinkFixture(t)
	users := []string{f.dana, f.kim, f.sam}
	errs := make([]error, len(users))
	var wg sync.WaitGroup
	for i, user := range users {
		wg.Go(func() { _, errs[i] = f.repo.Link(context.Background(), f.link(user, "U9", "shared")) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrAccountAlreadyLinked):
			t.Errorf("concurrent Link = %v, want nil or ErrAccountAlreadyLinked", err)
		}
	}
	if won != 1 {
		t.Errorf("%d users linked one outside account, want 1", won)
	}
}

func TestPostgres_IntegrationLinks_EmailMatch(t *testing.T) {
	f := newLinkFixture(t)
	ctx := context.Background()
	matching := IntegrationRef{Name: f.in.Name, UID: f.in.UID, EmailMatching: true}

	// The comparison ignores case.
	row, name, matched, err := f.repo.MatchByEmail(ctx, f.link("", "U1", "dana"), "dana.lee@EXAMPLE.org")
	if err != nil || !matched || row.UserID != f.dana || row.Method != LinkMethodEmail || name != "Dana Lee" {
		t.Fatalf("MatchByEmail = %+v, %q, %v, %v", row, name, matched, err)
	}
	// No member, and an empty address, match nobody.
	for _, email := range []string{"nobody@example.org", ""} {
		if _, _, matched, err := f.repo.MatchByEmail(ctx, f.link("", "U5", "x"), email); err != nil || matched {
			t.Errorf("MatchByEmail(%q) = %v, %v, want no match", email, matched, err)
		}
	}
	// Two members with one address match nobody.
	if _, err := f.raw.Exec(ctx, `UPDATE user_profiles SET email = 'KIM.WELLS@example.org' WHERE tenant_id = $1 AND id = $2`, f.tenant, f.sam); err != nil {
		t.Fatalf("duplicate an email: %v", err)
	}
	if _, _, matched, err := f.repo.MatchByEmail(ctx, f.link("", "U6", "kim"), "kim.wells@example.org"); err != nil || matched {
		t.Errorf("MatchByEmail of a shared address = %v, %v, want no match", matched, err)
	}
	// A member who holds a row for another account is not matched again.
	if _, _, matched, err := f.repo.MatchByEmail(ctx, f.link("", "U7", "dana-other"), "dana.lee@example.org"); err != nil || matched {
		t.Errorf("MatchByEmail for a member with a row = %v, %v, want no match", matched, err)
	}

	// The row resolves while email matching is on, and the caller decides when it is off.
	if _, err := f.raw.Exec(ctx, `UPDATE user_profiles SET roles = '{platform-admin}' WHERE tenant_id = $1 AND id = $2`, f.tenant, f.dana); err != nil {
		t.Fatalf("set roles: %v", err)
	}
	got, name, err := f.repo.ByExternalID(ctx, f.tenant, matching, "U1")
	if err != nil || got.Method != LinkMethodEmail || got.UserID != f.dana || name != "Dana Lee" || !slices.Equal(got.Roles, []string{"platform-admin"}) {
		t.Fatalf("ByExternalID = %+v, %q, %v", got, name, err)
	}
	if _, _, err := f.repo.ByExternalID(ctx, f.tenant, IntegrationRef{Name: f.in.Name, UID: "uid-2"}, "U1"); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("ByExternalID under another UID = %v, want ErrLinkNotFound", err)
	}

	// An email match is not a link the person can remove, and a sign-in replaces it.
	if err := f.repo.Unlink(ctx, f.tenant, f.in, f.dana); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("Unlink of an email match = %v, want ErrLinkNotFound", err)
	}
	// Kim signs in to the account that was matched to Dana by email.
	if _, err := f.repo.Link(ctx, f.link(f.kim, "U1", "kim")); err != nil {
		t.Fatalf("Link over an email match: %v", err)
	}
	wantEvents(t, f.linkEvents(t),
		"created U1 usr-dana email ",
		"removed U1 usr-dana email replaced",
		"created U1 usr-kim link ",
	)
}

func TestPostgres_IntegrationLinks_MembersAndCounts(t *testing.T) {
	f := newLinkFixture(t)
	ctx := context.Background()
	if _, err := f.repo.Link(ctx, f.link(f.dana, "U1", "dana")); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if _, _, matched, err := f.repo.MatchByEmail(ctx, f.link("", "U2", "kim"), "kim.wells@example.org"); err != nil || !matched {
		t.Fatalf("MatchByEmail = %v, %v", matched, err)
	}
	// A row of another integration, and a row of an earlier resource, count for neither.
	other := f.link(f.sam, "U3", "sam")
	other.Integration, other.IntegrationUID = "github-example-org", "uid-gh-old"
	if _, err := f.repo.Link(ctx, other); err != nil {
		t.Fatalf("Link in another integration: %v", err)
	}

	on := IntegrationRef{Name: f.in.Name, UID: f.in.UID, EmailMatching: true}
	off := IntegrationRef{Name: f.in.Name, UID: f.in.UID}
	page := IntegrationMemberFilter{Page: 1, Limit: 20}

	members, total, err := f.repo.Members(ctx, f.tenant, on, page)
	if err != nil || total != 3 || len(members) != 3 {
		t.Fatalf("Members = %+v, %d, %v", members, total, err)
	}
	// Sorted by display name: Dana Lee, Kim Wells, Sam Ito.
	if members[0].Method != LinkMethodLink || members[0].ExternalDisplayName != "dana" || members[0].LinkedAt.IsZero() ||
		members[1].Method != LinkMethodEmail || members[2].Method != "" {
		t.Errorf("Members with email matching on = %+v", members)
	}

	for _, tc := range []struct {
		name   string
		in     IntegrationRef
		filter IntegrationMemberFilter
		want   []string
	}{
		{"linked", on, IntegrationMemberFilter{State: "linked", Page: 1, Limit: 20}, []string{f.dana, f.kim}},
		{"linked without email matching", off, IntegrationMemberFilter{State: "linked", Page: 1, Limit: 20}, []string{f.dana}},
		{"not linked", on, IntegrationMemberFilter{State: "not_linked", Page: 1, Limit: 20}, []string{f.sam}},
		{"search by email", on, IntegrationMemberFilter{Search: "KIM.wells", Page: 1, Limit: 20}, []string{f.kim}},
		{"search by name", on, IntegrationMemberFilter{Search: "ito", Page: 1, Limit: 20}, []string{f.sam}},
		{"second page", on, IntegrationMemberFilter{Page: 2, Limit: 2}, []string{f.sam}},
	} {
		got, total, err := f.repo.Members(ctx, f.tenant, tc.in, tc.filter)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ids := make([]string, len(got))
		for i, m := range got {
			ids[i] = m.ID
		}
		if len(ids) != len(tc.want) || (tc.filter.Limit == 20 && total != len(tc.want)) || (tc.filter.Limit == 2 && total != 3) {
			t.Errorf("%s: ids = %v, total = %d, want %v", tc.name, ids, total, tc.want)
			continue
		}
		for i := range ids {
			if ids[i] != tc.want[i] {
				t.Errorf("%s: ids = %v, want %v", tc.name, ids, tc.want)
			}
		}
	}

	members3, linked, err := f.repo.Counts(ctx, f.tenant, []IntegrationRef{on, {Name: "github-example-org", UID: "uid-gh-new"}})
	if err != nil || members3 != 3 || linked[f.in.Name] != 2 || linked["github-example-org"] != 0 || len(linked) != 2 {
		t.Errorf("Counts = %d, %v, %v", members3, linked, err)
	}
	if _, linked, _ := f.repo.Counts(ctx, f.tenant, []IntegrationRef{off}); linked[f.in.Name] != 1 {
		t.Errorf("Counts with email matching off = %v, want 1", linked)
	}
}

// A linked user is a member while they have a profile and a live session and
// refresh token in the tenant.
func TestPostgres_IntegrationLinks_Membership(t *testing.T) {
	f := newLinkFixture(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = f.raw.Exec(ctx, `DELETE FROM identity_sessions WHERE tenant_id = $1`, f.tenant) })
	if _, err := f.repo.Link(ctx, f.link(f.dana, "U1", "dana")); err != nil {
		t.Fatalf("Link: %v", err)
	}
	member := func() bool {
		t.Helper()
		got, _, err := f.repo.ByExternalID(ctx, f.tenant, f.in, "U1")
		if err != nil {
			t.Fatalf("ByExternalID: %v", err)
		}
		return got.Member
	}
	if member() {
		t.Error("a user with no session is a member")
	}
	session := func(tenant string, refreshExpires time.Time) string {
		id := uuid.NewString()
		if _, err := f.raw.Exec(ctx, `
			INSERT INTO identity_sessions (id, jti, principal_id, principal_type, tenant_id, identity_source, created_at, expires_at)
			VALUES ($1, $1, $2, 'HUMAN', $3, 'FEDERATED', now(), now() + interval '1 hour')`, id, f.dana, tenant); err != nil {
			t.Fatalf("seed session: %v", err)
		}
		if _, err := f.raw.Exec(ctx, `
			INSERT INTO identity_refresh_tokens (id, session_id, token_hash, created_at, expires_at) VALUES ($1, $1, $1, now(), $2)`,
			id, refreshExpires); err != nil {
			t.Fatalf("seed refresh token: %v", err)
		}
		return id
	}
	other := "other-" + f.tenant
	t.Cleanup(func() { _, _ = f.raw.Exec(ctx, `DELETE FROM identity_sessions WHERE tenant_id = $1`, other) })
	session(other, time.Now().Add(time.Hour))
	session(f.tenant, time.Now().Add(-time.Minute))
	if member() {
		t.Error("a session in another tenant or an expired refresh token made a member")
	}
	live := session(f.tenant, time.Now().Add(time.Hour))
	if !member() {
		t.Error("a user with a live session is not a member")
	}
	if _, err := f.raw.Exec(ctx, `UPDATE identity_sessions SET revoked_at = now() WHERE id = $1`, live); err != nil {
		t.Fatal(err)
	}
	if member() {
		t.Error("a revoked session made a member")
	}
	session(f.tenant, time.Now().Add(time.Hour))
	if _, err := f.raw.Exec(ctx, `DELETE FROM user_profiles WHERE tenant_id = $1 AND id = $2`, f.tenant, f.dana); err != nil {
		t.Fatal(err)
	}
	if member() {
		t.Error("a user with no profile is a member")
	}
}

// The resolve read and the member list see only the caller's tenant.
func TestPostgres_IntegrationLinks_ReadsStayInTheTenant(t *testing.T) {
	f := newLinkFixture(t)
	ctx := context.Background()
	other := "other-" + f.tenant
	t.Cleanup(func() {
		for _, table := range []string{"integration_account_links", "user_profiles", "event_outbox", "events"} {
			_, _ = f.raw.Exec(ctx, `DELETE FROM `+table+` WHERE tenant_id = $1`, other)
		}
	})
	lee := UserProfile{ID: "usr-lee", TenantID: other, Email: "lee@example.org", DisplayName: "Lee Park", Roles: []string{}, UpdatedAt: time.Now()}
	if err := NewPostgresUserProfileRepository(storage.NewPool(f.raw)).Upsert(ctx, lee); err != nil {
		t.Fatalf("seed profile in another tenant: %v", err)
	}
	theirs := f.link(lee.ID, "U1", "lee")
	theirs.TenantID = other
	if _, err := f.repo.Link(ctx, theirs); err != nil {
		t.Fatalf("Link in another tenant: %v", err)
	}

	if _, _, err := f.repo.ByExternalID(ctx, f.tenant, f.in, "U1"); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("ByExternalID of another tenant's link = %v, want ErrLinkNotFound", err)
	}
	members, total, err := f.repo.Members(ctx, f.tenant, f.in, IntegrationMemberFilter{Page: 1, Limit: 20})
	if err != nil || total != 3 || len(members) != 3 {
		t.Errorf("Members = %+v, %d, %v, want the tenant's 3 members", members, total, err)
	}
}

func TestPostgres_IntegrationLinks_Sweep(t *testing.T) {
	f := newLinkFixture(t)
	ctx := context.Background()
	if _, err := f.repo.Link(ctx, f.link(f.dana, "U1", "dana")); err != nil {
		t.Fatalf("Link: %v", err)
	}
	gh := f.link(f.dana, "583231", "dana-lee")
	gh.Integration, gh.IntegrationUID, gh.Provider = "github-example-org", "uid-gh", "github"
	if _, err := f.repo.Link(ctx, gh); err != nil {
		t.Fatalf("Link in a second integration: %v", err)
	}
	otherTenant := f.link(f.dana, "U1", "dana")
	otherTenant.TenantID = "other-" + f.tenant
	if _, err := f.repo.Link(ctx, otherTenant); err != nil {
		t.Fatalf("Link in another tenant: %v", err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"integration_account_links", "event_outbox", "events"} {
			_, _ = f.raw.Exec(ctx, `DELETE FROM `+table+` WHERE tenant_id = $1`, otherTenant.TenantID)
		}
	})

	// Every integration still exists: nothing goes.
	if n, err := f.repo.Sweep(ctx, f.tenant, []IntegrationRef{f.in, {Name: "github-example-org", UID: "uid-gh"}}); err != nil || n != 0 {
		t.Fatalf("Sweep with every integration kept = %d, %v", n, err)
	}
	// The GitHub integration was deleted and declared again under a new UID.
	if n, err := f.repo.Sweep(ctx, f.tenant, []IntegrationRef{f.in, {Name: "github-example-org", UID: "uid-gh-2"}}); err != nil || n != 1 {
		t.Fatalf("Sweep after a redeclare = %d, %v, want 1", n, err)
	}
	// The last integration was deleted.
	if n, err := f.repo.Sweep(ctx, f.tenant, nil); err != nil || n != 1 {
		t.Fatalf("Sweep with no integrations = %d, %v, want 1", n, err)
	}
	if got, _ := f.repo.ListForUser(ctx, f.tenant, f.dana); len(got) != 0 {
		t.Errorf("rows after the sweeps = %+v, want none", got)
	}
	if got, _ := f.repo.ListForUser(ctx, otherTenant.TenantID, f.dana); len(got) != 1 {
		t.Errorf("another tenant's rows after the sweeps = %+v, want one", got)
	}
	events := f.linkEvents(t)
	wantEvents(t, events[len(events)-2:],
		"removed 583231 usr-dana link integration_removed",
		"removed U1 usr-dana link integration_removed",
	)

	// A link under a new UID clears the rows the earlier resource left behind.
	if _, err := f.repo.Link(ctx, f.link(f.kim, "U1", "kim")); err != nil {
		t.Fatalf("Link: %v", err)
	}
	renewed := f.link(f.dana, "U1", "dana")
	renewed.IntegrationUID = "uid-2"
	if _, err := f.repo.Link(ctx, renewed); err != nil {
		t.Fatalf("Link under a new UID over an earlier resource's row: %v", err)
	}
	if got, _ := f.repo.ListForUser(ctx, f.tenant, f.kim); len(got) != 0 {
		t.Errorf("the earlier resource's row survived: %+v", got)
	}
}
