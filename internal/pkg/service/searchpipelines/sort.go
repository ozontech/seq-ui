package searchpipelines

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

type sortCommand struct {
	stepRef
	by []sortColumn
}

type sortColumn struct {
	comparisonColumn
	Order *string `json:"order"`
}

func prepareSort(params map[string]string) (sortCommand, error) {
	var cmd sortCommand
	if err := decodeParams(params, map[string]any{
		"source": &cmd.stepRef,
		"by":     &cmd.by,
	}, "source", "by"); err != nil {
		return cmd, err
	}
	if len(cmd.by) == 0 {
		return cmd, errors.New("sort requires at least one column")
	}
	seen := make(map[string]bool, len(cmd.by))
	for _, col := range cmd.by {
		if err := col.validate(); err != nil {
			return cmd, err
		}
		if seen[col.Column] {
			return cmd, fmt.Errorf("duplicate sort column %q", col.Column)
		}
		seen[col.Column] = true
		if col.Order != nil && *col.Order != "asc" && *col.Order != "desc" {
			return cmd, fmt.Errorf("invalid sort order %q", *col.Order)
		}
	}
	return cmd, nil
}

func (c sortCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := c.sourceTable(run, summary)
	keys := make([][]comparisonValue, len(c.by))
	for i, col := range c.by {
		keys[i] = make([]comparisonValue, len(input.Rows))
		for j, row := range input.Rows {
			if err := ctx.Err(); err != nil {
				return Table{}, err
			}
			raw, ok := row.Data[col.Column]
			if !ok || nullToken(raw) {
				keys[i][j].null = true
				continue
			}
			if keys[i][j], ok = col.Mode.parse(raw); !ok {
				return Table{}, invalidFieldValue("sort", col.Column)
			}
		}
	}
	if len(input.Rows) < 2 {
		return input, nil
	}
	order := make([]int, len(input.Rows))
	for i := range order {
		order[i] = i
	}
	compare := func(a, b int) int {
		for i, col := range c.by {
			left, right := keys[i][a], keys[i][b]
			switch {
			case left.null && right.null:
				continue
			case left.null:
				return 1
			case right.null:
				return -1
			}
			if d := col.Mode.compare(left, right); d != 0 {
				if col.Order != nil && *col.Order == "desc" {
					return -d
				}
				return d
			}
		}
		return 0
	}
	var scratch []int
	if len(order) > sortBlockSize {
		scratch = make([]int, len(order)/2)
	}
	if err := sortRows(ctx, order, scratch, compare); err != nil {
		return Table{}, err
	}
	out := Table{Fields: input.Fields, Rows: make([]Row, len(order))}
	for i, index := range order {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		out.Rows[i] = input.Rows[index]
	}
	return out, nil
}

// Bound the work between cancellation checks in the standard stable sort.
const sortBlockSize = 256

func sortRows(ctx context.Context, rows, scratch []int, compare func(int, int) int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(rows) <= sortBlockSize {
		slices.SortStableFunc(rows, compare)
		return nil
	}
	mid := len(rows) / 2
	if err := sortRows(ctx, rows[:mid], scratch, compare); err != nil {
		return err
	}
	if err := sortRows(ctx, rows[mid:], scratch, compare); err != nil {
		return err
	}
	if compare(rows[mid-1], rows[mid]) <= 0 {
		return nil
	}
	left, right := scratch[:mid], rows[mid:]
	copy(left, rows[:mid])
	i := 0
	for len(left) > 0 && len(right) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if compare(left[0], right[0]) <= 0 {
			rows[i], left = left[0], left[1:]
		} else {
			rows[i], right = right[0], right[1:]
		}
		i++
	}
	copy(rows[i:], left)
	return nil
}
