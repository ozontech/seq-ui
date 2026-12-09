package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

func (w TimeRange) validate() error {
	if timestamppb.New(w.From).CheckValid() != nil || timestamppb.New(w.To).CheckValid() != nil {
		return errors.New("time range must contain valid timestamps")
	}
	if w.To.Before(w.From) {
		return errors.New("time range ends before it starts")
	}
	return nil
}

type searchWindowParams struct {
	From jsontext.Value `json:"from"`
	To   jsontext.Value `json:"to"`
}

type searchWindow struct {
	from searchBoundary
	to   searchBoundary
}

type searchBoundary struct {
	at        time.Time
	aggregate string
	field     *boundaryField
	offsetMS  int64
}

type boundaryField struct {
	Step   int    `json:"step"`
	Column string `json:"column"`
}

func prepareSearchWindow(params *searchWindowParams, window TimeRange, inputs map[string]runInput) (searchWindow, error) {
	if params == nil {
		return searchWindow{from: searchBoundary{at: window.From}, to: searchBoundary{at: window.To}}, nil
	}
	from, err := prepareBoundary(params.From, inputs)
	if err != nil {
		return searchWindow{}, fmt.Errorf("time_range.from: %w", err)
	}
	to, err := prepareBoundary(params.To, inputs)
	if err != nil {
		return searchWindow{}, fmt.Errorf("time_range.to: %w", err)
	}
	if from.field == nil && to.field == nil {
		if err := (TimeRange{From: from.at, To: to.at}).validate(); err != nil {
			return searchWindow{}, err
		}
	}
	return searchWindow{from: from, to: to}, nil
}

func prepareBoundary(raw jsontext.Value, inputs map[string]runInput) (searchBoundary, error) {
	if len(raw) == 0 {
		return searchBoundary{}, validationError("MISSING_PARAMETER", "both boundaries are required")
	}
	if raw.Kind() != jsontext.KindString {
		var ref struct {
			RunInput  *string        `json:"run_input"`
			Aggregate *string        `json:"aggregate"`
			Field     *boundaryField `json:"field"`
			OffsetMS  *int64         `json:"offset_ms"`
		}
		if err := unmarshalParam("time_range", raw, &ref); err != nil {
			return searchBoundary{}, err
		}
		if ref.RunInput == nil {
			if ref.Aggregate == nil || (*ref.Aggregate != "min" && *ref.Aggregate != "max") {
				return searchBoundary{}, errors.New("aggregate must be min or max")
			}
			if ref.Field == nil || !validField(ref.Field.Column) {
				return searchBoundary{}, errors.New("aggregate requires a field reference")
			}
			b := searchBoundary{aggregate: *ref.Aggregate, field: ref.Field}
			if ref.OffsetMS != nil {
				b.offsetMS = *ref.OffsetMS
			}
			return b, nil
		}
		if ref.Aggregate != nil || ref.Field != nil || ref.OffsetMS != nil {
			return searchBoundary{}, errors.New("run_input cannot be combined with aggregate parameters")
		}
		input, err := referencedInput(inputs, *ref.RunInput, "timestamp")
		if err != nil {
			return searchBoundary{}, err
		}
		raw = jsontext.Value(input.value)
	}
	value, ok := timeMode.parse(string(raw))
	if !ok {
		return searchBoundary{}, errors.New("boundary must contain a valid RFC3339 timestamp")
	}
	return searchBoundary{at: value.time}, nil
}

func (w searchWindow) resolve(ctx context.Context, tables []Table) (TimeRange, bool, error) {
	from, hasFrom, err := w.from.resolve(ctx, tables)
	if err != nil {
		return TimeRange{}, false, err
	}
	to, hasTo, err := w.to.resolve(ctx, tables)
	if err != nil {
		return TimeRange{}, false, err
	}
	if hasFrom && hasTo && to.Before(from) {
		return TimeRange{}, false, invalidFieldValue("search", "time_range")
	}
	return TimeRange{From: from, To: to}, hasFrom && hasTo, nil
}

func (b searchBoundary) resolve(ctx context.Context, tables []Table) (time.Time, bool, error) {
	if b.field == nil {
		return b.at, true, nil
	}
	var selected time.Time
	var found bool
	for _, row := range tables[b.field.Step-1].Rows {
		if err := ctx.Err(); err != nil {
			return time.Time{}, false, err
		}
		raw, ok := row.Data[b.field.Column]
		if !ok || nullToken(raw) {
			continue
		}
		v, ok := timeMode.parse(raw)
		if !ok {
			return time.Time{}, false, invalidFieldValue("search", b.field.Column)
		}
		if !found || (b.aggregate == "min" && v.time.Before(selected)) || (b.aggregate == "max" && v.time.After(selected)) {
			selected = v.time
			found = true
		}
	}
	if found && b.offsetMS != 0 {
		// A timestamp can span more years than a time.Duration can hold.
		seconds := selected.Unix() + b.offsetMS/1000
		nanos := int64(selected.Nanosecond()) + b.offsetMS%1000*int64(time.Millisecond)
		selected = time.Unix(seconds, nanos).UTC()
		if selected.Year() < 1 || selected.Year() > 9999 {
			return time.Time{}, false, invalidFieldValue("search", b.field.Column)
		}
	}
	return selected, found, nil
}
