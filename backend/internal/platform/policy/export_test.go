package policy

import (
	"bytes"
	"context"
	"fmt"

	"github.com/open-policy-agent/opa/v1/bundle"
	"github.com/open-policy-agent/opa/v1/rego"
)

// NewPerQueryEvaluator returns an evaluator holding the given tenant bundles,
// compiled as the engine did before the queries shared one store: every query
// activates the bundle into its own store and compiles the modules again.
// The parity test holds the shared store to its decisions.
func NewPerQueryEvaluator(ctx context.Context, bundles map[string][]byte) (Evaluator, error) {
	e := &engine{bundles: map[string]*tenantBundle{}}
	for tenantID, raw := range bundles {
		b, err := bundle.NewReader(bytes.NewReader(raw)).Read()
		if err != nil {
			return nil, fmt.Errorf("parse bundle: %w", err)
		}
		tb := &tenantBundle{}
		if grantsDoc, ok := b.Data["grants"].(map[string]any); ok {
			tb.denied, _ = grantsDoc["denied"].(bool)
		}
		for query, dst := range map[string]*rego.PreparedEvalQuery{
			scopesQuery:           &tb.scopesQuery,
			grantDetailQuery:      &tb.grantDetailQuery,
			roleDetailQuery:       &tb.roleDetailQuery,
			budgetQuery:           &tb.budgetQuery,
			budgetCategoriesQuery: &tb.categoriesQuery,
			roleBudgetsQuery:      &tb.roleBudgetsQuery,
			allBudgetsQuery:       &tb.allBudgetsQuery,
			tenantBudgetQuery:     &tb.tenantBudgetQuery,
		} {
			if *dst, err = rego.New(rego.Query(query), rego.ParsedBundle(tenantID, &b)).PrepareForEval(ctx); err != nil {
				return nil, fmt.Errorf("prepare %q: %w", query, err)
			}
		}
		decision, err := rego.New(rego.Query(decisionQuery), rego.ParsedBundle(tenantID, &b)).PrepareForEval(ctx)
		if err != nil {
			return nil, fmt.Errorf("prepare decision: %w", err)
		}
		tb.query = decision
		e.bundles[tenantID] = tb
	}
	return e, nil
}
