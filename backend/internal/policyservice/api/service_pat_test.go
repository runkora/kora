package api

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

func TestCreateGrant_PATVocabularySnapshot(t *testing.T) {
	calls := 0
	vocab := listedVocab{calls: &calls}
	var scopes []string
	for i := range 216 {
		scope := fmt.Sprintf("agents:runs:agent-%d:read", i)
		vocab.entries = append(vocab.entries, &vocabulary.ScopeEntry{Scope: scope})
		scopes = append(scopes, scope)
	}
	vocab.entries = append(vocab.entries, &vocabulary.ScopeEntry{Scope: "connection:ci:issues:read"})
	scopes = append(scopes, "connection:ci:issues:repo:read")
	repo := &writeRecordingGrants{}
	s := &Service{vocabRepo: vocab, grantRepo: repo, rebuild: &countingKicker{}}
	g, err := s.CreateGrant(t.Context(), "t1", grants.PrincipalTypePAT, "p1", scopes, nil, false)
	if err != nil || !slices.Equal(g.Scopes, scopes) || calls != 1 {
		t.Fatalf("grant = %v, err = %v, vocabulary reads = %d", g, err, calls)
	}
	_, err = s.CreateGrant(t.Context(), "t1", grants.PrincipalTypePAT, "p1", append(scopes, "unknown:scope"), nil, false)
	if _, ok := errors.AsType[*ScopeVocabularyError](err); !ok || repo.created != 1 {
		t.Fatalf("err = %v, writes = %d, want rejected scope without a write", err, repo.created)
	}
}
