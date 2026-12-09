package searchpipelines

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

type Step struct {
	Command      string
	Params       map[string]string
	ReturnResult bool
}

type TimeRange struct {
	From time.Time
	To   time.Time
}

type ExecuteRequest struct {
	Steps            []Step
	Env              string
	TimeRange        TimeRange
	InputDefinitions []RunInputDefinition
	Inputs           map[string]string
}

type RunResult struct {
	Status string
	Steps  []StepResult
	Error  *ExecutionError
}

type StepResult struct {
	Status     string
	ReasonCode string
	Summary    *StepSummary
	Error      *ExecutionError
	Table      *Table
}

type StepSummary struct {
	RowsIn     int64
	RowsOut    int64
	Unmatched  *int64
	DurationMS int64
	Search     *SearchSummary
}

type SearchSummary struct {
	Count    int64
	Attempts int64
	Result   *SearchResultCounts
}

type SearchResultCounts struct {
	Total    int64
	Returned int64
	Omitted  int64
}

type ExecutionError struct {
	Code      string
	StepIndex *int
	Details   map[string]string
}

func (e *ExecutionError) Error() string {
	if reason := e.Details["reason"]; reason != "" {
		return e.Code + ": " + reason
	}
	return e.Code
}

func limitExceeded(reason, name string, configured, observed int64) *ExecutionError {
	return &ExecutionError{Code: "limit_exceeded", Details: map[string]string{
		"reason":     reason,
		"limit_name": name,
		"configured": strconv.FormatInt(configured, 10),
		"observed":   strconv.FormatInt(observed, 10),
	}}
}

type execution struct {
	env    *searchEnv
	tables []Table
}

var errNoInputValues = errors.New("no input values")

func (s *service) Execute(ctx context.Context, req *ExecuteRequest) (*RunResult, error) {
	if req == nil {
		return nil, errors.New("execute request is required")
	}
	e, ok := s.envs[req.Env]
	if !ok {
		return nil, fmt.Errorf("unknown search env %q", req.Env)
	}
	if err := req.TimeRange.validate(); err != nil {
		return nil, err
	}
	inputs, err := resolveInputs(req.InputDefinitions, req.Inputs)
	if err != nil {
		return nil, err
	}
	plan, err := prepareSteps(req.Steps, req.TimeRange, e.envLimits.MaxSearchLimit, inputs)
	if err != nil {
		return nil, err
	}

	run := execution{env: e, tables: make([]Table, len(plan))}
	result := &RunResult{Steps: make([]StepResult, len(plan))}
	for i, step := range plan {
		if err := runContextError(ctx); err != nil {
			result.stop(i, err)
			return result, nil
		}
		state := &result.Steps[i]
		start := time.Now()
		state.Summary = &StepSummary{}
		table, err := step.execute(ctx, &run, state.Summary)
		state.Summary.DurationMS = time.Since(start).Milliseconds()
		if ctxErr := runContextError(ctx); ctxErr != nil {
			err = ctxErr
		}
		switch {
		case err == nil:
			state.Status = "succeeded"
		case errors.Is(err, errNoInputValues):
			state.Status = "skipped"
			state.ReasonCode = "no_input_values"
		default:
			result.stop(i, err)
			return result, nil
		}
		state.Summary.RowsOut = int64(len(table.Rows))
		if step.lastConsumerStep == 0 || req.Steps[i].ReturnResult {
			state.Table = &table
		}
		if step.lastConsumerStep != 0 {
			run.tables[i] = table
		}
		for _, source := range step.sources() {
			if plan[source-1].lastConsumerStep == i+1 {
				run.tables[source-1] = Table{}
			}
		}
	}
	if err := runContextError(ctx); err != nil {
		result.stop(len(plan), err)
	} else {
		result.Status = "succeeded"
	}
	return result, nil
}

func runContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func (r *RunResult) stop(i int, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		r.Status = "timed_out"
		r.Error = &ExecutionError{Code: "run_timeout"}
	case errors.Is(err, context.Canceled):
		r.Status = "canceled"
	default:
		r.Status = "failed"
		if !errors.As(err, &r.Error) {
			r.Error = &ExecutionError{Code: "internal_error"}
		}
	}
	if i < len(r.Steps) && r.Steps[i].Summary != nil {
		if r.Error != nil {
			stepNumber := i + 1
			r.Error.StepIndex = &stepNumber
		}
		r.Steps[i].Status = r.Status
		r.Steps[i].Error = r.Error
		i++
	}
	for j := range r.Steps[i:] {
		r.Steps[i+j] = StepResult{Status: "not_run", ReasonCode: "run_" + r.Status}
	}
}
