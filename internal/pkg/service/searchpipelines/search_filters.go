package searchpipelines

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"
)

type searchFilterParams struct {
	Field  string         `json:"field"`
	Values jsontext.Value `json:"values"`
}

type searchFilter struct {
	field   string
	values  []searchValue
	allowed map[searchValue]bool
}

func prepareSearchFilters(params []searchFilterParams, inputs map[string]runInput) ([]searchFilter, error) {
	seen := make(map[string]bool, len(params))
	filters := make([]searchFilter, 0, len(params))
	for _, p := range params {
		if !validSearchField(p.Field) || seen[p.Field] {
			return nil, fmt.Errorf("invalid or duplicate filter field %q", p.Field)
		}
		seen[p.Field] = true
		filter, err := p.prepare(inputs)
		if err != nil {
			return nil, fmt.Errorf("filter %q: %w", p.Field, err)
		}
		filters = append(filters, filter)
	}
	return filters, nil
}

func (p searchFilterParams) prepare(inputs map[string]runInput) (searchFilter, error) {
	filter := searchFilter{field: p.Field}
	raw := p.Values
	if len(raw) == 0 {
		return filter, validationError("MISSING_PARAMETER", "values is required")
	}
	var items []jsontext.Value
	var timestamps bool
	if raw.Kind() == jsontext.KindBeginObject {
		var ref struct {
			RunInput string `json:"run_input"`
		}
		if err := unmarshalParam("values", raw, &ref); err != nil {
			return filter, err
		}
		input, err := referencedInput(inputs, ref.RunInput, "")
		if err != nil {
			return filter, err
		}
		timestamps = strings.TrimSuffix(input.typ, "_list") == "timestamp"
		raw = jsontext.Value(input.value)
		if raw.Kind() != jsontext.KindBeginArray {
			items = []jsontext.Value{raw}
		}
	}
	if items == nil {
		if err := json.Unmarshal(raw, &items); err != nil {
			return filter, errors.New("values must be an array or a run input reference")
		}
	}
	filter.allowed = make(map[searchValue]bool, len(items))
	for _, item := range items {
		value, ok := parseSearchValue(string(item))
		if !ok || (len(filter.values) > 0 && filter.values[0].kind != value.kind) {
			return filter, errors.New("values must be scalars of the same type")
		}
		if timestamps {
			t, _ := timeMode.parse(string(item))
			value.text = t.time.Format(time.RFC3339Nano)
		}
		if !filter.allowed[value] {
			filter.allowed[value] = true
			filter.values = append(filter.values, value)
		}
	}
	return filter, nil
}

type searchValue struct {
	kind byte
	text string
}

const (
	searchString byte = iota + 1
	searchNumber
	searchBoolean
)

func parseSearchValue(raw string) (searchValue, bool) {
	raw = strings.Trim(raw, " \t\n\r")
	switch jsontext.Value(raw).Kind() {
	case jsontext.KindString:
		text, err := jsontext.AppendUnquote(nil, raw)
		return searchValue{kind: searchString, text: string(text)}, err == nil
	case jsontext.KindNumber:
		if number, ok := parseDecimal(raw); ok {
			digits, _ := number.FloatPrec()
			return searchValue{kind: searchNumber, text: number.FloatString(digits)}, true
		}
	case jsontext.KindTrue, jsontext.KindFalse:
		return searchValue{kind: searchBoolean, text: raw}, raw == "true" || raw == "false"
	}
	return searchValue{}, false
}

func rowSearchValue(row Row, field string) (searchValue, error) {
	raw, ok := row.Data[field]
	if !ok || nullToken(raw) {
		return searchValue{}, nil
	}
	value, ok := parseSearchValue(raw)
	if !ok {
		return searchValue{}, invalidFieldValue("search", field)
	}
	return value, nil
}

func (s *searchCommand) matchesFilters(row Row) (bool, error) {
	match := true
	for _, filter := range s.filters {
		value, err := rowSearchValue(row, filter.field)
		if err != nil {
			return false, err
		}
		if !filter.allowed[value] {
			match = false
		}
	}
	return match, nil
}
