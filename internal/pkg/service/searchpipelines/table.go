package searchpipelines

import (
	"context"
	"encoding/binary"
	"encoding/json/jsontext"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ozontech/seq-ui/internal/pkg/mask"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

// Table rows and fields can be shared by multiple steps. Commands treat them as immutable.
type Table struct {
	Fields []string `json:"fields"`
	Rows   []Row    `json:"rows"`
}

type Row struct {
	Data           map[string]string `json:"data"`
	SourceEventIDs []string          `json:"source_event_ids"`
}

func appendTupleValue(dst []byte, token string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(token))+1)
	return append(dst, token...)
}

func (s *searchCommand) resultTable(ctx context.Context, events []*seqapi.Event, masker *mask.Masker, source Table, tuples map[string][]int) (Table, error) {
	fields := map[string]struct{}{"__event.id": {}, "__event.time": {}}
	for _, field := range s.carryFields {
		if _, ok := fields[field]; ok {
			return Table{}, fieldCollision("search", field)
		}
		fields[field] = struct{}{}
	}
	table := Table{Rows: []Row{}}
	if s.from == nil && len(s.filters) == 0 {
		table.Rows = make([]Row, 0, len(events))
	}
	var values []searchValue
	var key []byte
	if s.from != nil {
		values = make([]searchValue, len(s.from.fields))
	}
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		row, failure := rowFromEvent(event, masker)
		if failure != nil {
			return Table{}, failure
		}
		for _, field := range s.carryFields {
			if _, ok := row.Data[field]; ok {
				return Table{}, fieldCollision("search", field)
			}
		}
		match, err := s.matchesFilters(row)
		if err != nil {
			return Table{}, err
		}
		var rows []int
		if s.from != nil {
			complete, err := readSearchTuple(row, s.from.fields, values)
			if err != nil {
				return Table{}, err
			}
			if !complete {
				continue
			}
			key = appendSearchTuple(key[:0], values)
			var ok bool
			if rows, ok = tuples[string(key)]; !ok {
				continue
			}
		}
		if !match {
			continue
		}
		for field := range row.Data {
			fields[field] = struct{}{}
		}
		if len(s.carryFields) == 0 {
			table.Rows = append(table.Rows, row)
			continue
		}
		for _, index := range rows {
			if err := ctx.Err(); err != nil {
				return Table{}, err
			}
			table.Rows = append(table.Rows, carryRow(row, source.Rows[index], s.carryFields, len(rows) > 1))
		}
	}
	table.Fields = slices.Sorted(maps.Keys(fields))
	return table, nil
}

func fieldCollision(command, field string) *ExecutionError {
	return &ExecutionError{Code: "command_error", Details: map[string]string{
		"command": command,
		"reason":  "field_collision",
		"field":   field,
	}}
}

func carryRow(event, source Row, fields []string, cloneData bool) Row {
	for _, field := range fields {
		if raw, ok := source.Data[field]; ok {
			if cloneData {
				event.Data = maps.Clone(event.Data)
				cloneData = false
			}
			event.Data[field] = raw
		}
	}
	event.SourceEventIDs = mergeEventIDs(event.SourceEventIDs, source.SourceEventIDs)
	return event
}

func mergeEventIDs(left, right []string) []string {
	if len(left) > len(right) {
		left, right = right, left
	}
	switch len(left) {
	case 0:
		return right
	case 1:
		pos, found := slices.BinarySearch(right, left[0])
		if found {
			return right
		}
		return slices.Insert(slices.Clip(right), pos, left[0])
	}
	if slices.Equal(left, right) {
		return right
	}
	ids := make([]string, 0, len(left)+len(right))
	for len(left) > 0 && len(right) > 0 {
		switch strings.Compare(left[0], right[0]) {
		case -1:
			ids = append(ids, left[0])
			left = left[1:]
		case 1:
			ids = append(ids, right[0])
			right = right[1:]
		default:
			ids = append(ids, left[0])
			left = left[1:]
			right = right[1:]
		}
	}
	ids = append(ids, left...)
	return append(ids, right...)
}

func rowFromEvent(event *seqapi.Event, masker *mask.Masker) (Row, *ExecutionError) {
	if event.Time.CheckValid() != nil {
		return Row{}, &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{"reason": "invalid_value", "field": "__event.time"}}
	}
	data := event.Data
	if data == nil {
		data = make(map[string]string, 2)
	}
	if masker != nil {
		masker.Mask(data)
	}
	for name, value := range data {
		if strings.HasPrefix(name, "__event.") {
			return Row{}, &ExecutionError{Code: "command_error", Details: map[string]string{"reason": "field_collision", "field": name}}
		}
		if name == "" || strings.ContainsRune(name, 0) || !utf8.ValidString(name) || !utf8.ValidString(value) {
			return Row{}, &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{"reason": "invalid_value"}}
		}
	}
	id, err := jsontext.AppendQuote(nil, event.Id)
	if err != nil {
		return Row{}, &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{"reason": "invalid_value", "field": "__event.id"}}
	}
	data["__event.id"] = string(id)
	data["__event.time"] = `"` + event.Time.AsTime().Format(time.RFC3339Nano) + `"`
	return Row{Data: data, SourceEventIDs: []string{event.Id}}, nil
}
