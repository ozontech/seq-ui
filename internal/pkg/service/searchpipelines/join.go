package searchpipelines

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

type joinCommand struct {
	left          stepRef
	right         stepRef
	leftKeys      []string
	rightKeys     []string
	rightFields   []string
	keepUnmatched bool
}

type joinKeyPair struct {
	Left  string `json:"left"`
	Right string `json:"right"`
}

func prepareJoin(params map[string]string) (joinCommand, error) {
	var cmd joinCommand
	var keys []joinKeyPair
	if err := decodeParams(params, map[string]any{
		"left":           &cmd.left,
		"right":          &cmd.right,
		"keys":           &keys,
		"right_fields":   &cmd.rightFields,
		"keep_unmatched": &cmd.keepUnmatched,
	}, "left", "right", "keys"); err != nil {
		return cmd, err
	}
	if len(keys) == 0 {
		return cmd, errors.New("join requires at least one key pair")
	}
	pairs := make(map[joinKeyPair]bool, len(keys))
	cmd.leftKeys = make([]string, len(keys))
	cmd.rightKeys = make([]string, len(keys))
	for i, key := range keys {
		if !validField(key.Left) || !validField(key.Right) || pairs[key] {
			return cmd, fmt.Errorf("invalid or duplicate join key pair (%q, %q)", key.Left, key.Right)
		}
		pairs[key] = true
		cmd.leftKeys[i], cmd.rightKeys[i] = key.Left, key.Right
	}
	seen := make(map[string]bool, len(cmd.rightFields))
	for _, field := range cmd.rightFields {
		if !validField(field) || seen[field] {
			return cmd, fmt.Errorf("invalid or duplicate right field %q", field)
		}
		seen[field] = true
	}
	return cmd, nil
}

func (c joinCommand) sources() []int {
	return []int{c.left.Step, c.right.Step}
}

func (c joinCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	left := c.left.sourceTable(run, summary)
	right := c.right.sourceTable(run, summary)
	fields, names, err := c.resultFields(ctx, left.Fields, right.Fields)
	if err != nil {
		return Table{}, err
	}
	rows, unmatched, err := c.matchRows(ctx, left.Rows, right.Rows, names)
	if err != nil {
		return Table{}, err
	}
	summary.Unmatched = &unmatched
	return Table{Fields: fields, Rows: rows}, nil
}

func (c joinCommand) resultFields(ctx context.Context, leftFields, rightFields []string) ([]string, map[string]string, error) {
	if c.rightFields != nil {
		rightFields = c.rightFields
	}
	if len(rightFields) == 0 {
		return leftFields, nil, nil
	}
	prefix := "step_" + strconv.Itoa(c.right.Step) + "."
	names := make(map[string]string, len(rightFields))
	fields := make([]string, 0, len(leftFields)+len(rightFields))
	fields = append(fields, leftFields...)
	for _, name := range rightFields {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		target := prefix + name
		if _, exists := slices.BinarySearch(leftFields, target); exists {
			return nil, nil, fieldCollision("join", target)
		}
		names[name] = target
		fields = append(fields, target)
	}
	slices.Sort(fields)
	return fields, names, nil
}

func (c joinCommand) matchRows(ctx context.Context, left, right []Row, names map[string]string) ([]Row, int64, error) {
	if len(left) == 0 || len(right) == 0 {
		if c.keepUnmatched {
			return left, int64(len(left)), nil
		}
		return []Row{}, int64(len(left)), nil
	}
	index := make(map[string][]int)
	var key []byte
	var complete bool
	for i, row := range right {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if key, complete = appendJoinKey(key[:0], row, c.rightKeys); complete {
			tuple := string(key)
			index[tuple] = append(index[tuple], i)
		}
	}

	rows := []Row{}
	if c.keepUnmatched {
		rows = make([]Row, 0, len(left))
	}
	var unmatched int64
	for _, row := range left {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		var matches []int
		if key, complete = appendJoinKey(key[:0], row, c.leftKeys); complete {
			matches = index[string(key)]
		}
		if len(matches) == 0 {
			unmatched++
			if c.keepUnmatched {
				rows = append(rows, row)
			}
			continue
		}
		for _, i := range matches {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			rows = append(rows, joinRow(row, right[i], names))
		}
	}
	return rows, unmatched, nil
}

func appendJoinKey(dst []byte, row Row, fields []string) ([]byte, bool) {
	for _, field := range fields {
		value, ok := row.Data[field]
		if !ok || nullToken(value) {
			return dst, false
		}
		dst = appendTupleValue(dst, value)
	}
	return dst, true
}

func joinRow(left, right Row, names map[string]string) Row {
	if len(names) > 0 {
		data := projectRow(right.Data, names)
		if len(data) > 0 {
			maps.Copy(data, left.Data)
			left.Data = data
		}
	}
	left.SourceEventIDs = mergeEventIDs(left.SourceEventIDs, right.SourceEventIDs)
	return left
}
