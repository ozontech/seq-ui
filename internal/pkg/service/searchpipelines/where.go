package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
)

type whereCommand struct {
	stepRef
	conditions []whereCondition
}

type whereCondition struct {
	Left struct {
		Column string `json:"column"`
	} `json:"left"`
	Op    string          `json:"op"`
	Mode  *comparisonMode `json:"mode"`
	Right *whereOperand   `json:"right"`
}

type whereOperand struct {
	Column   *string        `json:"column"`
	RunInput *string        `json:"run_input"`
	Literal  jsontext.Value `json:"literal"`
	constant comparisonValue
}

func prepareWhere(params map[string]string, inputs map[string]runInput) (whereCommand, error) {
	var cmd whereCommand
	if err := decodeParams(params, map[string]any{
		"source":     &cmd.stepRef,
		"conditions": &cmd.conditions,
	}, "source", "conditions"); err != nil {
		return cmd, err
	}
	if len(cmd.conditions) == 0 {
		return cmd, errors.New("where requires at least one condition")
	}
	for i := range cmd.conditions {
		if err := cmd.conditions[i].prepare(inputs); err != nil {
			return cmd, fmt.Errorf("conditions[%d]: %w", i, err)
		}
	}
	return cmd, nil
}

func (c *whereCondition) prepare(inputs map[string]runInput) error {
	if !validField(c.Left.Column) {
		return fmt.Errorf("invalid left column %q", c.Left.Column)
	}
	switch c.Op {
	case "exists", "not_exists", "is_null", "not_null":
		if c.Right != nil || c.Mode != nil {
			return fmt.Errorf("%s takes only a left column", c.Op)
		}
		return nil
	case "eq", "ne", "lt", "le", "gt", "ge":
		if c.Mode == nil {
			return validationError("MISSING_PARAMETER", "%s requires mode", c.Op)
		}
		if c.Right == nil {
			return validationError("MISSING_PARAMETER", "%s requires right", c.Op)
		}
		if !c.Mode.valid() {
			return fmt.Errorf("unknown comparison mode %q", *c.Mode)
		}
	default:
		return fmt.Errorf("unknown operator %q", c.Op)
	}
	return c.Right.prepare(*c.Mode, inputs)
}

func (o *whereOperand) prepare(mode comparisonMode, inputs map[string]runInput) error {
	var raw string
	switch {
	case o.Column != nil && o.RunInput == nil && o.Literal == nil:
		if !validField(*o.Column) {
			return fmt.Errorf("invalid right column %q", *o.Column)
		}
		return nil
	case o.RunInput != nil && o.Column == nil && o.Literal == nil:
		name := *o.RunInput
		input, ok := inputs[name]
		if !ok {
			return validationError("INVALID_REFERENCE", "unknown run input %q", name)
		}
		expected := string(mode)
		if mode == timeMode {
			expected = "timestamp"
		}
		if input.typ != expected {
			return validationError("INVALID_PARAMETER_TYPE", "run input %q must be declared as %s", name, expected)
		}
		if input.value == "" {
			return validationError("INVALID_INPUT", "missing referenced run input %q", name)
		}
		raw = input.value
	case o.Literal != nil && o.Column == nil && o.RunInput == nil:
		if o.Literal.Kind() != jsontext.KindString && o.Literal.Kind() != jsontext.KindNumber {
			return errors.New("literal must be a string or number")
		}
		raw = string(o.Literal)
	default:
		return errors.New("right requires exactly one of column, literal, or run_input")
	}
	var ok bool
	o.constant, ok = mode.parse(raw)
	if !ok {
		return validationError("INVALID_PARAMETER_TYPE", "right operand is invalid for %s comparison", mode)
	}
	return nil
}

func (c whereCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := c.sourceTable(run, summary)
	out := Table{Fields: input.Fields, Rows: make([]Row, 0)}
	for _, row := range input.Rows {
		match := true
		for i := range c.conditions {
			if err := ctx.Err(); err != nil {
				return Table{}, err
			}
			ok, err := c.conditions[i].matches(row)
			if err != nil {
				return Table{}, err
			}
			if !ok {
				match = false
			}
		}
		if match {
			out.Rows = append(out.Rows, row)
		}
	}
	return out, nil
}

func (c *whereCondition) matches(row Row) (bool, error) {
	left, present := row.Data[c.Left.Column]
	switch c.Op {
	case "exists":
		return present, nil
	case "not_exists":
		return !present, nil
	case "is_null":
		return present && nullToken(left), nil
	case "not_null":
		return present && !nullToken(left), nil
	}
	if !present || nullToken(left) {
		return false, nil
	}
	right := c.Right.constant
	if c.Right.Column != nil {
		raw, ok := row.Data[*c.Right.Column]
		if !ok || nullToken(raw) {
			return false, nil
		}
		if right, ok = c.Mode.parse(raw); !ok {
			return false, invalidFieldValue("where", *c.Right.Column)
		}
	}
	value, ok := c.Mode.parse(left)
	if !ok {
		return false, invalidFieldValue("where", c.Left.Column)
	}
	order := c.Mode.compare(value, right)
	switch c.Op {
	case "eq":
		return order == 0, nil
	case "ne":
		return order != 0, nil
	case "lt":
		return order < 0, nil
	case "le":
		return order <= 0, nil
	case "gt":
		return order > 0, nil
	case "ge":
		return order >= 0, nil
	default:
		return false, fmt.Errorf("unknown operator %q", c.Op)
	}
}
