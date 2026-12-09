package searchpipelines

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type renameCommand struct {
	stepRef
	fields       map[string]string
	destinations map[string]bool
}

func prepareRename(params map[string]string) (renameCommand, error) {
	var cmd renameCommand
	if err := decodeParams(params, map[string]any{
		"source": &cmd.stepRef,
		"fields": &cmd.fields,
	}, "source", "fields"); err != nil {
		return cmd, err
	}
	if len(cmd.fields) == 0 {
		return cmd, errors.New("rename requires at least one field")
	}
	cmd.destinations = make(map[string]bool, len(cmd.fields))
	for from, to := range cmd.fields {
		if !validField(from) {
			return cmd, fmt.Errorf("invalid source field %q", from)
		}
		if !validField(to) || strings.HasPrefix(to, "__event.") {
			return cmd, fmt.Errorf("invalid destination field %q", to)
		}
		if cmd.destinations[to] {
			return cmd, fmt.Errorf("duplicate destination field %q", to)
		}
		cmd.destinations[to] = true
	}
	return cmd, nil
}

func (c renameCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := c.sourceTable(run, summary)
	names := make(map[string]string, len(input.Fields))
	for _, name := range input.Fields {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		if to, ok := c.fields[name]; ok {
			names[name] = to
			continue
		}
		if c.destinations[name] {
			return Table{}, &ExecutionError{Code: "command_error", Details: map[string]string{
				"command": "rename",
				"reason":  "field_collision",
				"field":   name,
			}}
		}
		names[name] = name
	}
	return projectFields(ctx, input, names)
}
