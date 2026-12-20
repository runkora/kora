package roles

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// errDiscard rolls back a test transaction so no row reaches a running relay.
var errDiscard = errors.New("discard test rows")

func TestPostgres_RoleEvents(t *testing.T) {
	repo, tenant := testRolesRepo(t)
	pool := repo.(*postgresRepository).pool
	err := storage.WithTransaction(context.Background(), pool, func(ctx context.Context, _ pgx.Tx) error {
		original := &RoleEntry{TenantID: tenant, Role: "eng", Scopes: []string{"agents:read"}}
		create := WriteCondition{CreateOnly: true}
		if err := repo.Upsert(ctx, original, create); err != nil {
			t.Fatalf("create: %v", err)
		}
		edit := &RoleEntry{TenantID: tenant, Role: "eng", Scopes: []string{"agents:read", "runs:read"}}
		if err := repo.Upsert(ctx, edit, create); !errors.Is(err, ErrRoleExists) {
			t.Fatalf("duplicate create: %v", err)
		}
		expected := WriteCondition{ExpectedID: original.ID, ExpectedScopes: original.Scopes}
		if err := repo.Upsert(ctx, edit, expected); err != nil {
			t.Fatalf("update: %v", err)
		}
		if err := repo.Upsert(ctx, original, expected); !errors.Is(err, ErrRoleChanged) {
			t.Fatalf("stale update: %v", err)
		}
		if err := repo.Upsert(ctx, original, WriteCondition{ExpectedID: "replaced", ExpectedScopes: edit.Scopes}); !errors.Is(err, ErrRoleChanged) {
			t.Fatalf("update after replacement: %v", err)
		}
		if err := repo.Delete(ctx, tenant, "eng"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := repo.Upsert(ctx, original, expected); !errors.Is(err, ErrRoleChanged) {
			t.Fatalf("update after deletion: %v", err)
		}
		declared := &RoleEntry{TenantID: tenant, Role: "sre", Scopes: []string{"agents:read"}, ResourceName: "oncall", ResourceUID: "uid-1"}
		if err := repo.UpsertDeclared(ctx, declared); err != nil {
			t.Fatalf("UpsertDeclared: %v", err)
		}
		// Renaming the role the resource declares deletes the old row and creates the new one.
		renamed := &RoleEntry{TenantID: tenant, Role: "ops", Scopes: []string{"agents:read"}, ResourceName: "oncall", ResourceUID: "uid-1"}
		if err := repo.UpsertDeclared(ctx, renamed); err != nil {
			t.Fatalf("UpsertDeclared: %v", err)
		}
		rows, err := pool.Query(ctx, `SELECT type, envelope->>'subject' FROM event_outbox WHERE tenant_id = $1 ORDER BY position`, tenant)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Type, Subject string }])
		if err != nil {
			t.Fatal(err)
		}
		want := []struct{ Type, Subject string }{
			{string(events.RoleCreated), "roles/eng"}, {string(events.RoleUpdated), "roles/eng"}, {string(events.RoleDeleted), "roles/eng"},
			{string(events.RoleCreated), "roles/sre"}, {string(events.RoleDeleted), "roles/sre"}, {string(events.RoleCreated), "roles/ops"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("events = %v, want %v", got, want)
		}
		return errDiscard
	})
	if !errors.Is(err, errDiscard) {
		t.Fatal(err)
	}
}

func TestPostgres_RoleDescription(t *testing.T) {
	repo, tenant := testRolesRepo(t)
	pool := repo.(*postgresRepository).pool
	err := storage.WithTransaction(t.Context(), pool, func(ctx context.Context, _ pgx.Tx) error {
		entry := &RoleEntry{TenantID: tenant, Role: "reviewer", Scopes: []string{"a:read"}, Budget: &BudgetAssignment{LimitUSD: 10, ResetCadence: "monthly"}}
		if err := repo.Upsert(ctx, entry, WriteCondition{CreateOnly: true}); err != nil {
			t.Fatal(err)
		}
		cond := WriteCondition{ExpectedID: entry.ID, ExpectedScopes: entry.Scopes, ExpectedDescription: new("")}
		const note = "Private review guidance"
		edit := &RoleEntry{TenantID: tenant, Role: entry.Role, Scopes: entry.Scopes, Description: note}
		if err := repo.Upsert(ctx, edit, cond); err != nil {
			t.Fatal(err)
		}
		if err := repo.Upsert(ctx, entry, cond); !errors.Is(err, ErrRoleChanged) {
			t.Fatalf("stale description was accepted: %v", err)
		}
		legacy := &RoleEntry{TenantID: tenant, Role: entry.Role, Scopes: entry.Scopes}
		if err := repo.Upsert(ctx, legacy, WriteCondition{PreserveDescription: true}); err != nil {
			t.Fatal(err)
		}
		listed, err := repo.ListByTenant(ctx, tenant, nil, 10, 0)
		if err != nil || len(listed) != 1 || listed[0].Description != note || legacy.Description != note || legacy.Budget == nil || *legacy.Budget != *entry.Budget {
			t.Fatalf("legacy edit lost description or budget: %+v, %v", legacy, err)
		}
		cond.ExpectedDescription = new(note)
		if err = repo.Upsert(ctx, entry, cond); err != nil {
			t.Fatal(err)
		}
		saved, err := repo.GetByRole(ctx, tenant, entry.Role)
		if err != nil || saved.Description != "" {
			t.Fatalf("cleared role: %+v, %v", saved, err)
		}
		var updates, descriptions, leaks int
		err = pool.QueryRow(ctx, `SELECT count(*),
            count(*) FILTER (WHERE envelope->'data'->'changed' = '["description"]'::jsonb),
            count(*) FILTER (WHERE strpos(envelope::text,$2)>0)
            FROM event_outbox WHERE tenant_id=$1 AND type=$3`, tenant, note, events.RoleUpdated).Scan(&updates, &descriptions, &leaks)
		if err != nil || updates != 2 || descriptions != 2 || leaks != 0 {
			t.Fatalf("description audit: updates=%d descriptions=%d leaks=%d err=%v", updates, descriptions, leaks, err)
		}
		return errDiscard
	})
	if !errors.Is(err, errDiscard) {
		t.Fatal(err)
	}
}
