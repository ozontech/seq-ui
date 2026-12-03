package accesspolicy

import (
	"context"
	"strconv"
	"strings"

	"github.com/ozontech/seq-ui/internal/app/types"
)

// ResourceAccess holds the PDP scope of a single protected resource: its
// predicates are OR-ed, conditions within a predicate are AND-ed.
type ResourceAccess struct {
	Resource   string
	Predicates []Predicate
}

// Predicate is a conjunction of scope conditions.
type Predicate struct {
	Conditions []Condition
}

// Condition is a single equality scope condition.
type Condition struct {
	Field string
	Value string
}

// combineQuery joins the user filter and the enforced policy expression
// with an AND. The user filter may be empty, then only the policy applies.
func combineQuery(userQuery, policyQuery string, seqQL bool) string {
	if !seqQL {
		return joinFilterAndPolicy(userQuery, policyQuery)
	}
	filter, pipes := splitSeqQL(userQuery)
	return joinFilterAndPolicy(filter, policyQuery) + pipes
}

func joinFilterAndPolicy(filter, policyQuery string) string {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return policyQuery
	}
	return "(" + filter + ") and (" + policyQuery + ")"
}

// isSeqQL reports whether the request uses the SeqQL pipeline dialect.
func isSeqQL(ctx context.Context) bool {
	return types.GetUseSeqQL(ctx) != ""
}

// splitSeqQL splits a SeqQL query into the filter part and the pipeline
// part starting from the first unquoted `|`. The pipeline part keeps its
// leading `|` and is prefixed with a space. Only quotes are interpreted,
// no full query parsing is performed.
func splitSeqQL(query string) (filter, pipes string) {
	var (
		quote     rune
		escaped   bool
		inComment bool
	)
	for i, r := range query {
		if inComment {
			if r == '\n' {
				inComment = false
			}
			continue
		}
		switch {
		case quote != 0:
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if r == quote {
				quote = 0
			}
		case r == '#' && startsComment(query, i):
			inComment = true
		case r == '\'' || r == '"' || r == '`':
			quote = r
		case r == '|':
			return strings.TrimSpace(query[:i]), " " + query[i:]
		}
	}
	return strings.TrimSpace(query), ""
}

// startsComment reports whether the byte at position i starts a `#` comment:
// a `#` not attached to a preceding word is treated as a comment start.
func startsComment(query string, i int) bool {
	if i == 0 {
		return true
	}
	switch query[i-1] {
	case ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

// buildPolicyQuery builds the enforced policy expression:
// for each resource the resource field condition is AND-ed with its scope,
// scope predicates are OR-ed, conditions within a predicate are AND-ed and
// the rights of different resources are OR-ed. An empty scope means
// unrestricted access and contributes only the resource field condition.
func buildPolicyQuery(access []ResourceAccess, resourceField string) string {
	terms := make([]string, 0, len(access))
	for _, ra := range access {
		term := quoteQueryValue(resourceField) + ":" + quoteQueryValue(ra.Resource)
		if len(ra.Predicates) > 0 {
			term += " and " + scopeExpr(ra.Predicates)
		}
		terms = append(terms, term)
	}
	if len(terms) == 1 {
		return terms[0]
	}
	for i, term := range terms {
		terms[i] = "(" + term + ")"
	}
	return strings.Join(terms, " or ")
}

func scopeExpr(predicates []Predicate) string {
	exprs := make([]string, 0, len(predicates))
	for _, p := range predicates {
		exprs = append(exprs, predicateExpr(p))
	}
	if len(exprs) == 1 {
		return exprs[0]
	}
	return "(" + strings.Join(exprs, " or ") + ")"
}

func predicateExpr(p Predicate) string {
	exprs := make([]string, 0, len(p.Conditions))
	for _, c := range p.Conditions {
		exprs = append(exprs, quoteQueryValue(c.Field)+":"+quoteQueryValue(c.Value))
	}
	if len(exprs) == 1 {
		return exprs[0]
	}
	return "(" + strings.Join(exprs, " and ") + ")"
}

func quoteQueryValue(s string) string {
	return strings.ReplaceAll(strconv.Quote(s), "*", `\*`)
}
