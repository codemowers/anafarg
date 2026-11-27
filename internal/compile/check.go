package compile

import (
	"fmt"

	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// AuthorizationError is a selector the viewer may not evaluate.
type AuthorizationError struct{ Msg string }

func (e *AuthorizationError) Error() string { return e.Msg }

// Check parses expr with the Prometheus parser and enforces, on every vector
// selector, an exact job matcher for a discovered job and, for tenant-scoped
// jobs, exactly the viewer's tenant matcher. Because the leaves are scoped,
// aggregation, arithmetic and joins cannot widen what is read.
func Check(expr string, cat *catalog.Catalog, scope Scope) error {
	node, err := parser.NewParser(parser.Options{}).ParseExpr(expr)
	if err != nil {
		return fmt.Errorf("compiled expression does not parse: %w", err)
	}
	var failure error
	parser.Inspect(node, func(n parser.Node, _ []parser.Node) error {
		if failure != nil {
			return failure
		}
		vs, ok := n.(*parser.VectorSelector)
		if !ok {
			return nil
		}
		failure = checkSelector(vs, cat, scope)
		return failure
	})
	return failure
}

func checkSelector(vs *parser.VectorSelector, cat *catalog.Catalog, scope Scope) error {
	var job *labels.Matcher
	for _, m := range vs.LabelMatchers {
		if m.Name != "job" {
			continue
		}
		if job != nil {
			return &AuthorizationError{Msg: fmt.Sprintf("selector %s has several job matchers", vs)}
		}
		job = m
	}
	if job == nil || job.Type != labels.MatchEqual {
		return &AuthorizationError{Msg: fmt.Sprintf("selector %s lacks an exact job matcher", vs)}
	}
	j, ok := cat.Jobs[job.Value]
	if !ok {
		return &AuthorizationError{Msg: fmt.Sprintf("job %q is not discovered", job.Value)}
	}
	if scope.All {
		return nil
	}
	if j.TenancyUnknown {
		return &AuthorizationError{Msg: fmt.Sprintf("tenancy of job %q is unknown", j.Name)}
	}
	label := scope.tenantLabel(cat, j)
	if label == "" {
		return nil
	}
	if scope.Strict && len(scope.Namespaces) == 0 {
		return &AuthorizationError{Msg: "this link has no namespaces"}
	}
	// Matchers are conjunctive: further matchers on the tenant label only
	// narrow the result, so the scope matcher just has to be present.
	want := scope.Matcher()
	found := false
	for _, m := range vs.LabelMatchers {
		if m.Name == label && m.Type == labels.MatchRegexp && m.Value == want {
			found = true
		}
	}
	if !found {
		return &AuthorizationError{Msg: fmt.Sprintf("selector %s on tenant job %q lacks the namespace scope", vs, j.Name)}
	}
	return nil
}
