package accesspolicy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func Test_splitSeqQL(t *testing.T) {
	tests := []struct {
		name   string
		query  string
		filter string
		pipes  string
	}{
		{
			name:   "no pipes",
			query:  "level:error and service:api",
			filter: "level:error and service:api",
		},
		{
			name:   "simple pipes",
			query:  "level:error | fields message | count",
			filter: "level:error",
			pipes:  " | fields message | count",
		},
		{
			name:   "quoted single pipe is not a separator",
			query:  `message:'a | b' | fields message`,
			filter: `message:'a | b'`,
			pipes:  " | fields message",
		},
		{
			name:   "quoted double pipe is not a separator",
			query:  `message:"x | y" | fields message`,
			filter: `message:"x | y"`,
			pipes:  " | fields message",
		},
		{
			name:   "backtick pipe is not a separator",
			query:  "message:`x | y` | fields message",
			filter: "message:`x | y`",
			pipes:  " | fields message",
		},
		{
			name:   "escaped quote inside quotes",
			query:  `message:'it\'s | ok' | fields message`,
			filter: `message:'it\'s | ok'`,
			pipes:  " | fields message",
		},
		{
			name:   "backslash in backticks does not escape",
			query:  `message:'a\\' | fields message`,
			filter: `message:'a\\'`,
			pipes:  " | fields message",
		},
		{
			name:   "pipe in comment is not a separator",
			query:  "# comment | with pipe\nlevel:error | fields message",
			filter: "# comment | with pipe\nlevel:error",
			pipes:  " | fields message",
		},
		{
			name:   "only pipes",
			query:  "| fields message",
			filter: "",
			pipes:  " | fields message",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter, pipes := splitSeqQL(tt.query)
			require.Equal(t, tt.filter, filter)
			require.Equal(t, tt.pipes, pipes)
		})
	}
}

func Test_quoteQueryValue(t *testing.T) {
	tests := []struct {
		in  string
		out string
	}{
		{"database", `"database"`},
		{"with space", `"with space"`},
		{`with "quote"`, `"with \"quote\""`},
		{`back\slash`, `"back\\slash"`},
		{"wild*card", `"wild\*card"`},
		{"*", `"\*"`},
		{"значение", `"значение"`},
		{"", `""`},
	}

	for _, tt := range tests {
		require.Equal(t, tt.out, quoteQueryValue(tt.in))
	}
}

func Test_buildPolicyQuery(t *testing.T) {
	tests := []struct {
		name          string
		access        []ResourceAccess
		resourceField string
		expected      string
	}{
		{
			name: "single db single predicate single condition",
			access: []ResourceAccess{
				{Resource: "db1", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "level", Value: "error"}}},
				}},
			},
			resourceField: "database",
			expected:      `"database":"db1" and "level":"error"`,
		},
		{
			name: "multiple conditions are AND-ed",
			access: []ResourceAccess{
				{Resource: "db1", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "a", Value: "1"}, {Field: "b", Value: "2"}}},
				}},
			},
			resourceField: "database",
			expected:      `"database":"db1" and ("a":"1" and "b":"2")`,
		},
		{
			name: "multiple predicates are OR-ed",
			access: []ResourceAccess{
				{Resource: "db1", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "level", Value: "error"}}},
					{Conditions: []Condition{{Field: "level", Value: "warning"}}},
				}},
			},
			resourceField: "database",
			expected:      `"database":"db1" and ("level":"error" or "level":"warning")`,
		},
		{
			name: "multiple resources are OR-ed",
			access: []ResourceAccess{
				{Resource: "db1", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "level", Value: "error"}}},
				}},
				{Resource: "db2", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "level", Value: "info"}}},
				}},
			},
			resourceField: "database",
			expected:      `("database":"db1" and "level":"error") or ("database":"db2" and "level":"info")`,
		},
		{
			name: "empty scope contributes only resource field condition",
			access: []ResourceAccess{
				{Resource: "db1"},
			},
			resourceField: "database",
			expected:      `"database":"db1"`,
		},
		{
			name: "unrestricted resource is OR-ed with scoped resource",
			access: []ResourceAccess{
				{Resource: "db1"},
				{Resource: "db2", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "level", Value: "error"}}},
				}},
			},
			resourceField: "database",
			expected:      `("database":"db1") or ("database":"db2" and "level":"error")`,
		},
		{
			name: "wildcards and special characters are escaped",
			access: []ResourceAccess{
				{Resource: "db*", Predicates: []Predicate{
					{Conditions: []Condition{{Field: "msg", Value: `a*b "c" \d`}}},
				}},
			},
			resourceField: "database",
			expected:      `"database":"db\*" and "msg":"a\*b \"c\" \\d"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, buildPolicyQuery(tt.access, tt.resourceField))
		})
	}
}

func Test_combineQuery(t *testing.T) {
	policy := `"database":"db1" and "level":"error"`

	tests := []struct {
		name      string
		userQuery string
		policy    string
		seqQL     bool
		expected  string
	}{
		{
			name:      "empty user query",
			userQuery: "",
			policy:    policy,
			expected:  policy,
		},
		{
			name:      "legacy query is wrapped with parens and AND",
			userQuery: "service:api",
			policy:    policy,
			expected:  `(service:api) and (` + policy + `)`,
		},
		{
			name:      "seqql pipes are preserved",
			userQuery: "level:error | fields message | count",
			policy:    policy,
			seqQL:     true,
			expected:  `(level:error) and (` + policy + `) | fields message | count`,
		},
		{
			name:      "seqql empty filter keeps only policy and pipes",
			userQuery: "| fields message",
			policy:    policy,
			seqQL:     true,
			expected:  policy + ` | fields message`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, combineQuery(tt.userQuery, tt.policy, tt.seqQL))
		})
	}
}
