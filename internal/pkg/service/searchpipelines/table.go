package searchpipelines

import (
	"context"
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

func tableFromEvents(ctx context.Context, events []*seqapi.Event, masker *mask.Masker) (Table, error) {
	fields := map[string]struct{}{"__event.id": {}, "__event.time": {}}
	table := Table{Rows: make([]Row, len(events))}
	for i, event := range events {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		row, failure := rowFromEvent(event, masker, fields)
		if failure != nil {
			return Table{}, failure
		}
		table.Rows[i] = row
	}
	table.Fields = slices.Sorted(maps.Keys(fields))
	return table, nil
}

func rowFromEvent(event *seqapi.Event, masker *mask.Masker, fields map[string]struct{}) (Row, *ExecutionError) {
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
		fields[name] = struct{}{}
	}
	id, err := jsontext.AppendQuote(nil, event.Id)
	if err != nil {
		return Row{}, &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{"reason": "invalid_value", "field": "__event.id"}}
	}
	data["__event.id"] = string(id)
	data["__event.time"] = `"` + event.Time.AsTime().Format(time.RFC3339Nano) + `"`
	return Row{Data: data, SourceEventIDs: []string{event.Id}}, nil
}
