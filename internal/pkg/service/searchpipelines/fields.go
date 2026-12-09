package searchpipelines

import (
	"context"
	"fmt"
	"slices"
)

type fieldSelectionCommand struct {
	stepRef
	keep   bool
	fields map[string]string
}

func prepareFieldSelection(params map[string]string, keep bool) (fieldSelectionCommand, error) {
	cmd := fieldSelectionCommand{keep: keep}
	var fields []string
	if err := decodeParams(params, map[string]any{
		"source": &cmd.stepRef,
		"fields": &fields,
	}, "source", "fields"); err != nil {
		return cmd, err
	}
	cmd.fields = make(map[string]string, len(fields))
	for _, name := range fields {
		if !validField(name) {
			return cmd, fmt.Errorf("invalid field %q", name)
		}
		if _, ok := cmd.fields[name]; ok {
			return cmd, fmt.Errorf("duplicate field %q", name)
		}
		cmd.fields[name] = name
	}
	return cmd, nil
}

func (c fieldSelectionCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := c.sourceTable(run, summary)
	if c.keep {
		return projectFields(ctx, input, c.fields)
	}
	if len(c.fields) == 0 {
		return input, nil
	}
	names := make(map[string]string, len(input.Fields))
	for _, name := range input.Fields {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		if _, ignore := c.fields[name]; !ignore {
			names[name] = name
		}
	}
	return projectFields(ctx, input, names)
}

// names maps retained input fields to their output names, including fields absent from every row.
func projectFields(ctx context.Context, input Table, names map[string]string) (Table, error) {
	sameRows := true
	for _, name := range input.Fields {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		if names[name] != name {
			sameRows = false
			break
		}
	}
	if sameRows && len(names) == len(input.Fields) {
		return input, nil
	}
	out := Table{Fields: make([]string, 0, len(names)), Rows: input.Rows}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		out.Fields = append(out.Fields, name)
	}
	slices.Sort(out.Fields)
	if sameRows {
		return out, nil
	}
	out.Rows = make([]Row, len(input.Rows))
	for i, row := range input.Rows {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		out.Rows[i] = Row{Data: projectRow(row.Data, names), SourceEventIDs: row.SourceEventIDs}
	}
	return out, nil
}

func projectRow(data, names map[string]string) map[string]string {
	out := make(map[string]string, min(len(data), len(names)))
	if len(names) < len(data) {
		for from, to := range names {
			if value, ok := data[from]; ok {
				out[to] = value
			}
		}
	} else {
		for from, value := range data {
			if to, ok := names[from]; ok {
				out[to] = value
			}
		}
	}
	return out
}
