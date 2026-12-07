package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
)

type command interface {
	sources() []int
	execute(context.Context, *execution, *StepSummary) (Table, error)
}

type plannedStep struct {
	command
	lastConsumerStep int
}

func prepareSteps(steps []Step, window TimeRange, maxEnvLimit int32) ([]plannedStep, error) {
	if len(steps) == 0 {
		return nil, errors.New("a pipeline must have at least one step")
	}
	plan := make([]plannedStep, len(steps))
	for i, step := range steps {
		var cmd command
		var err error
		switch step.Command {
		case "search":
			cmd, err = prepareSearch(step.Params, window, maxEnvLimit)
		case "head":
			cmd, err = prepareHead(step.Params)
		default:
			err = errors.New("unknown command")
		}
		if err != nil {
			return nil, fmt.Errorf("step %d (%s): %w", i+1, step.Command, err)
		}
		for _, source := range cmd.sources() {
			if source < 1 || source > i {
				return nil, fmt.Errorf("step %d: source must reference a preceding step", i+1)
			}
			plan[source-1].lastConsumerStep = i + 1
		}
		plan[i].command = cmd
	}
	return plan, nil
}

// each parameter contains a single JSON value, including strings and step references
func decodeParams(params map[string]string, fields map[string]any) error {
	for name, raw := range params {
		dest, ok := fields[name]
		if !ok {
			return fmt.Errorf("unknown parameter %q", name)
		}
		value := jsontext.Value(raw)
		if value.Kind() == jsontext.KindNull {
			return fmt.Errorf("parameter %q cannot be null", name)
		}
		// normalize equivalent JSON numbers before decoding integer parameters and step references
		if err := value.Canonicalize(); err != nil {
			return fmt.Errorf("invalid parameter %q: %w", name, err)
		}
		if err := json.Unmarshal(value, dest, json.RejectUnknownMembers(true)); err != nil {
			return fmt.Errorf("invalid parameter %q: %w", name, err)
		}
	}
	return nil
}

type stepRef struct {
	Step int `json:"step"`
}

type headCommand struct {
	source stepRef
	count  int64
}

func prepareHead(params map[string]string) (headCommand, error) {
	h := headCommand{count: -1}
	if err := decodeParams(params, map[string]any{"source": &h.source, "count": &h.count}); err != nil {
		return h, err
	}
	if h.count < 0 || h.count > 1<<53-1 {
		return h, errors.New("count must be a nonnegative safe integer")
	}
	return h, nil
}

func (h headCommand) sources() []int { return []int{h.source.Step} }

func (h headCommand) execute(_ context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := run.tables[h.source.Step-1]
	summary.RowsIn = int64(len(input.Rows))
	if h.count >= summary.RowsIn {
		return input, nil
	}
	return Table{Fields: input.Fields, Rows: slices.Clone(input.Rows[:h.count])}, nil
}
