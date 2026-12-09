package searchpipelines

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var searchFieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

func validSearchField(name string) bool {
	return validField(name) && searchFieldName.MatchString(name)
}

type searchSourceParams struct {
	Source stepRef `json:"source"`
	Keys   []struct {
		Field  string `json:"field"`
		Column string `json:"column"`
	} `json:"keys"`
}

type searchSource struct {
	stepRef
	fields  []string
	columns []string
}

func (p *searchSourceParams) prepare() (*searchSource, error) {
	if len(p.Keys) == 0 {
		return nil, errors.New("from_step requires at least one key")
	}
	source := &searchSource{stepRef: p.Source}
	seen := make(map[string]bool, len(p.Keys))
	for _, key := range p.Keys {
		if !validSearchField(key.Field) || seen[key.Field] {
			return nil, fmt.Errorf("invalid or duplicate search key field %q", key.Field)
		}
		if !validField(key.Column) {
			return nil, fmt.Errorf("invalid source column %q", key.Column)
		}
		seen[key.Field] = true
		source.fields = append(source.fields, key.Field)
		source.columns = append(source.columns, key.Column)
	}
	return source, nil
}

func (s *searchCommand) buildQuery(ctx context.Context, source Table) (string, map[string][]int, error) {
	if s.from == nil && len(s.filters) == 0 {
		return s.query, nil, nil
	}
	var query strings.Builder
	query.WriteByte('(')
	query.WriteString(s.query)
	query.WriteByte(')')
	empty := false
	for _, filter := range s.filters {
		if len(filter.values) == 0 {
			empty = true
			continue
		}
		query.WriteString(" AND ")
		query.WriteString(filter.field)
		query.WriteString(":in(")
		for i, value := range filter.values {
			if err := ctx.Err(); err != nil {
				return "", nil, err
			}
			if !validSearchLiteral(value.text) {
				return "", nil, invalidFieldValue("search", filter.field)
			}
			if i != 0 {
				query.WriteByte(',')
			}
			writeSearchLiteral(&query, value.text)
		}
		query.WriteByte(')')
	}
	var tuples map[string][]int
	if s.from != nil {
		var err error
		tuples, err = s.from.writeQuery(ctx, &query, source, len(s.carryFields) != 0)
		if err != nil {
			return "", nil, err
		}
		if len(tuples) == 0 {
			empty = true
		}
	}
	if empty {
		return "", nil, nil
	}
	return query.String(), tuples, nil
}

func (s *searchSource) writeQuery(ctx context.Context, query *strings.Builder, source Table, carry bool) (map[string][]int, error) {
	query.WriteString(" AND ")
	if len(s.fields) == 1 {
		query.WriteString(s.fields[0])
		query.WriteString(":in")
	}
	query.WriteByte('(')
	tuples := make(map[string][]int)
	values := make([]searchValue, len(s.fields))
	var key []byte
	for i, row := range source.Rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		complete, err := readSearchTuple(row, s.columns, values)
		if err != nil {
			return nil, err
		}
		for j, value := range values {
			if !validSearchLiteral(value.text) {
				return nil, invalidFieldValue("search", s.columns[j])
			}
		}
		if !complete {
			continue
		}
		key = appendSearchTuple(key[:0], values)
		rows, seen := tuples[string(key)]
		if !seen {
			s.writeTuple(query, values, len(tuples) == 0)
		}
		if carry {
			tuples[string(key)] = append(rows, i)
		} else if !seen {
			tuples[string(key)] = nil
		}
	}
	query.WriteByte(')')
	return tuples, nil
}

func (s *searchSource) writeTuple(query *strings.Builder, values []searchValue, first bool) {
	if len(values) == 1 {
		if !first {
			query.WriteByte(',')
		}
		writeSearchLiteral(query, values[0].text)
		return
	}
	if !first {
		query.WriteString(" OR ")
	}
	query.WriteByte('(')
	for i, value := range values {
		if i != 0 {
			query.WriteString(" AND ")
		}
		query.WriteString(s.fields[i])
		query.WriteByte(':')
		writeSearchLiteral(query, value.text)
	}
	query.WriteByte(')')
}

func readSearchTuple(row Row, fields []string, values []searchValue) (bool, error) {
	complete := true
	for i, field := range fields {
		value, err := rowSearchValue(row, field)
		if err != nil {
			return false, err
		}
		values[i] = value
		if value.kind == 0 {
			complete = false
		}
	}
	return complete, nil
}

func appendSearchTuple(dst []byte, values []searchValue) []byte {
	for _, value := range values {
		dst = append(dst, value.kind)
		dst = binary.AppendUvarint(dst, uint64(len(value.text)))
		dst = append(dst, value.text...)
	}
	return dst
}

var searchLiteralEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func validSearchLiteral(text string) bool {
	// Logging has no confirmed literal spelling for '*' or line breaks.
	for _, r := range text {
		if r == '*' || r < ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func writeSearchLiteral(query *strings.Builder, text string) {
	query.WriteByte('"')
	query.WriteString(searchLiteralEscaper.Replace(text))
	query.WriteByte('"')
}
