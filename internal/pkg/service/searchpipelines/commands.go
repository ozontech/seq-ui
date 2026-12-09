package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
)

type command interface {
	sources() []int
	execute(context.Context, *execution, *StepSummary) (Table, error)
}

type plannedStep struct {
	command
	lastConsumerStep int
}

type ValidationError struct {
	Code string
	err  error
}

func (e *ValidationError) Error() string {
	return e.Code + ": " + e.err.Error()
}

func validationError(code, format string, args ...any) *ValidationError {
	return &ValidationError{Code: code, err: fmt.Errorf(format, args...)}
}

func prepareSteps(steps []Step, window TimeRange, maxEnvLimit int32, inputs map[string]runInput) ([]plannedStep, error) {
	if len(steps) == 0 {
		return nil, errors.New("a pipeline must have at least one step")
	}
	plan := make([]plannedStep, len(steps))
	for i, step := range steps {
		var cmd command
		var err error
		switch step.Command {
		case "search":
			cmd, err = prepareSearch(step.Params, window, maxEnvLimit, inputs)
		case "head":
			cmd, err = prepareHead(step.Params)
		case "where":
			cmd, err = prepareWhere(step.Params, inputs)
		case "sort":
			cmd, err = prepareSort(step.Params)
		case "dedup":
			cmd, err = prepareDedup(step.Params)
		case "join":
			cmd, err = prepareJoin(step.Params)
		case "diff":
			cmd, err = prepareDiff(step.Params)
		case "keep_fields", "ignore_fields":
			cmd, err = prepareFieldSelection(step.Params, step.Command == "keep_fields")
		case "rename":
			cmd, err = prepareRename(step.Params)
		default:
			err = validationError("UNKNOWN_COMMAND", "unknown command %q", step.Command)
		}
		if err != nil {
			var issue *ValidationError
			if !errors.As(err, &issue) {
				err = &ValidationError{Code: "INVALID_PARAMETER_TYPE", err: err}
			}
			return nil, fmt.Errorf("step %d (%s): %w", i+1, step.Command, err)
		}
		for _, source := range cmd.sources() {
			if source < 1 || source > i {
				return nil, validationError("INVALID_REFERENCE", "step %d: source must reference a preceding step", i+1)
			}
			plan[source-1].lastConsumerStep = i + 1
		}
		plan[i].command = cmd
	}
	return plan, nil
}

// each parameter contains a single JSON value, including strings and step references
func decodeParams(params map[string]string, fields map[string]any, required ...string) error {
	for _, name := range required {
		if _, ok := params[name]; !ok {
			return validationError("MISSING_PARAMETER", "parameter %q is required", name)
		}
	}
	for name, raw := range params {
		dest, ok := fields[name]
		if !ok {
			return validationError("UNKNOWN_PARAMETER", "unknown parameter %q", name)
		}
		value, err := parameterJSON(raw)
		if err != nil {
			return fmt.Errorf("invalid parameter %q: %w", name, err)
		}
		if err := unmarshalParam(name, value, dest); err != nil {
			return err
		}
	}
	return nil
}

func unmarshalParam(name string, value jsontext.Value, dest any) error {
	err := json.Unmarshal(value, dest, json.RejectUnknownMembers(true))
	if errors.Is(err, json.ErrUnknownName) {
		return validationError("UNKNOWN_PARAMETER", "parameter %q: %w", name, err)
	}
	if err != nil {
		return fmt.Errorf("invalid parameter %q: %w", name, err)
	}
	return nil
}

// Check numbers before JCS rounds them to binary64, including literals inside operands.
func parameterJSON(raw string) (jsontext.Value, error) {
	dec := jsontext.NewDecoder(strings.NewReader(raw))
	for {
		token, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch token.Kind() {
		case jsontext.KindNull:
			return nil, errors.New("null is not allowed")
		case jsontext.KindNumber:
			n, err := token.Float()
			if err != nil || math.Abs(n) >= 1<<53 {
				return nil, errors.New("number exceeds the safe numeric range")
			}
		}
	}
	value := jsontext.Value(raw)
	err := value.Canonicalize()
	return value, err
}

type stepRef struct {
	Step int `json:"step"`
}

func (r stepRef) sources() []int {
	return []int{r.Step}
}

func (r stepRef) sourceTable(run *execution, summary *StepSummary) Table {
	input := run.tables[r.Step-1]
	summary.RowsIn += int64(len(input.Rows))
	return input
}

type headCommand struct {
	stepRef
	count int64
}

func prepareHead(params map[string]string) (headCommand, error) {
	h := headCommand{count: -1}
	if err := decodeParams(params, map[string]any{"source": &h.stepRef, "count": &h.count}); err != nil {
		return h, err
	}
	if h.count < 0 || h.count > 1<<53-1 {
		return h, errors.New("count must be a nonnegative safe integer")
	}
	return h, nil
}

func (h headCommand) execute(_ context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := h.sourceTable(run, summary)
	if h.count >= summary.RowsIn {
		return input, nil
	}
	return Table{Fields: input.Fields, Rows: slices.Clone(input.Rows[:h.count])}, nil
}
