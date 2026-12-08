package searchpipelines

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
)

type dedupCommand struct {
	stepRef
	keys []string
	keep string
	by   *comparisonColumn
}

func prepareDedup(params map[string]string) (dedupCommand, error) {
	cmd := dedupCommand{keep: "first"}
	if err := decodeParams(params, map[string]any{
		"source": &cmd.stepRef,
		"keys":   &cmd.keys,
		"keep":   &cmd.keep,
		"by":     &cmd.by,
	}, "source", "keys"); err != nil {
		return cmd, err
	}
	if len(cmd.keys) == 0 {
		return cmd, errors.New("dedup requires at least one key")
	}
	seen := make(map[string]bool, len(cmd.keys))
	for _, key := range cmd.keys {
		if !validField(key) || seen[key] {
			return cmd, fmt.Errorf("invalid or duplicate dedup key %q", key)
		}
		seen[key] = true
	}
	switch cmd.keep {
	case "first", "last":
		if cmd.by != nil {
			return cmd, fmt.Errorf("keep=%s does not take by", cmd.keep)
		}
	case "min", "max":
		if cmd.by == nil {
			return cmd, validationError("MISSING_PARAMETER", "keep=%s requires by", cmd.keep)
		}
		if err := cmd.by.validate(); err != nil {
			return cmd, err
		}
	default:
		return cmd, fmt.Errorf("unknown keep value %q", cmd.keep)
	}
	return cmd, nil
}

func (c dedupCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := c.sourceTable(run, summary)
	out := Table{Fields: input.Fields, Rows: make([]Row, 0)}
	groups := make(map[string]int)
	var selected []comparisonValue
	var key []byte
	for _, row := range input.Rows {
		if err := ctx.Err(); err != nil {
			return Table{}, err
		}
		var value comparisonValue
		if c.by != nil {
			raw, ok := row.Data[c.by.Column]
			if !ok || nullToken(raw) {
				return Table{}, invalidFieldValue("dedup", c.by.Column)
			}
			if value, ok = c.by.Mode.parse(raw); !ok {
				return Table{}, invalidFieldValue("dedup", c.by.Column)
			}
		}
		key = appendTuple(key[:0], row, c.keys)
		index, ok := groups[string(key)]
		if !ok {
			groups[string(key)] = len(out.Rows)
			out.Rows = append(out.Rows, row)
			if c.by != nil {
				selected = append(selected, value)
			}
			continue
		}
		if c.by != nil {
			d := c.by.Mode.compare(value, selected[index])
			if (c.keep == "min" && d < 0) || (c.keep == "max" && d > 0) {
				selected[index] = value
				out.Rows[index] = row
			}
		} else if c.keep == "last" {
			out.Rows[index] = row
		}
	}
	return out, nil
}

// A zero length prefix denotes a missing field. Present tokens use length + 1.
func appendTuple(dst []byte, row Row, fields []string) []byte {
	for _, field := range fields {
		token, ok := row.Data[field]
		if !ok {
			dst = append(dst, 0)
			continue
		}
		dst = binary.AppendUvarint(dst, uint64(len(token))+1)
		dst = append(dst, token...)
	}
	return dst
}
