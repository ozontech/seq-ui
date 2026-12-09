package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math/big"
	"reflect"
	"slices"
	"strconv"
)

// JSON null decodes to nil. A missing field or array index is a different value.
var absentJSON = struct{}{}

type diffNumber struct {
	raw   string
	exact *big.Rat
}

func (n diffNumber) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteValue(jsontext.Value(n.raw))
}

func diffJSONOptions(ctx context.Context) json.Options {
	decode := json.UnmarshalFromFunc(func(dec *jsontext.Decoder, dst *any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if dec.PeekKind() != jsontext.KindNumber {
			return errors.ErrUnsupported
		}
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		raw := token.String()
		number, ok := parseDecimal(raw)
		if !ok {
			return strconv.ErrRange
		}
		*dst = diffNumber{raw: raw, exact: number}
		return nil
	})
	// Check cancellation while marshaling the children of an emitted subtree.
	encode := json.MarshalToFunc(func(_ *jsontext.Encoder, _ *any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.ErrUnsupported
	})
	return json.JoinOptions(json.WithUnmarshalers(decode), json.WithMarshalers(encode), json.Deterministic(true))
}

func (d *rowDiff) compareJSON(ctx context.Context) error {
	if d.jsonOptions == nil {
		d.jsonOptions = diffJSONOptions(ctx)
	}
	left, err := d.document(ctx, d.pair.Left, d.pair.LeftEncoding)
	if err != nil {
		return err
	}
	right, err := d.document(ctx, d.pair.Right, d.pair.RightEncoding)
	if err != nil {
		return err
	}
	return d.walkJSON(ctx, left, right, d.pair.include, d.pair.ignore)
}

func (d *rowDiff) document(ctx context.Context, field string, encoding *string) (any, error) {
	raw, ok := d.source.Data[field]
	if !ok {
		return absentJSON, nil
	}
	var value any
	err := json.Unmarshal([]byte(raw), &value, d.jsonOptions)
	if err == nil && encoding != nil && *encoding == "string" {
		text, ok := value.(string)
		if !ok {
			return nil, d.invalidDocument(field, "invalid_value")
		}
		raw = text
		value = nil
		err = json.Unmarshal([]byte(raw), &value, d.jsonOptions)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, strconv.ErrRange) && jsontext.Value(raw).IsValid() {
			return nil, d.invalidDocument(field, "invalid_value")
		}
		return nil, d.invalidDocument(field, "invalid_json")
	}
	return value, nil
}

func (d *rowDiff) invalidDocument(field, reason string) *ExecutionError {
	return &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{
		"command": "diff",
		"pair":    d.pair.Name,
		"field":   field,
		"reason":  reason,
	}}
}

func (p diffSegment) lookup(value any) any {
	if p.isIndex {
		if array, ok := value.([]any); ok && p.index < len(array) {
			return array[p.index]
		}
	} else if object, ok := value.(map[string]any); ok {
		if field, found := object[p.key]; found {
			return field
		}
	}
	return absentJSON
}

func (d *rowDiff) walkJSON(ctx context.Context, left, right any, include, ignore *diffPaths) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if (ignore != nil && ignore.whole) || (left == absentJSON && right == absentJSON) {
		return nil
	}
	visit := func(part diffSegment, selected *diffPaths) error {
		d.path = append(d.path, part)
		err := d.walkJSON(ctx, part.lookup(left), part.lookup(right), selected, ignore.child(part))
		d.path = d.path[:len(d.path)-1]
		return err
	}
	if include != nil && !include.whole {
		for _, part := range include.order {
			if err := visit(part, include.children[part]); err != nil {
				return err
			}
		}
		return nil
	}
	var kind string
	switch {
	case left == absentJSON:
		kind = "missing_left"
	case right == absentJSON:
		kind = "missing_right"
	case reflect.TypeOf(left) != reflect.TypeOf(right):
		kind = "type_changed"
	default:
		switch l := left.(type) {
		case map[string]any:
			r := right.(map[string]any)
			keys := make([]string, 0, max(len(l), len(r)))
			for key := range l {
				keys = append(keys, key)
			}
			for key := range r {
				if _, found := l[key]; !found {
					keys = append(keys, key)
				}
			}
			slices.Sort(keys)
			for _, key := range keys {
				if err := visit(diffSegment{key: key}, nil); err != nil {
					return err
				}
			}
			return nil
		case []any:
			for i := range max(len(l), len(right.([]any))) {
				if err := visit(diffSegment{index: i, isIndex: true}, nil); err != nil {
					return err
				}
			}
			return nil
		case diffNumber:
			if l.exact.Cmp(right.(diffNumber).exact) == 0 {
				return nil
			}
		default:
			if left == right {
				return nil
			}
		}
		kind = "changed"
	}
	data := d.add(d.path.String(), kind)
	if left != absentJSON {
		raw, err := d.jsonText(ctx, left, ignore)
		if err != nil {
			return err
		}
		data["diff.left"] = raw
	}
	if right != absentJSON {
		raw, err := d.jsonText(ctx, right, ignore)
		if err != nil {
			return err
		}
		data["diff.right"] = raw
	}
	return nil
}

func (d *rowDiff) jsonText(ctx context.Context, value any, ignore *diffPaths) (string, error) {
	value, err := omitDiffPaths(ctx, value, ignore)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(value, d.jsonOptions)
	return string(raw), err
}

// An emitted subtree belongs to this pair and will not be compared again.
func omitDiffPaths(ctx context.Context, value any, ignore *diffPaths) (any, error) {
	if ignore == nil {
		return value, nil
	}
	switch v := value.(type) {
	case map[string]any:
		for part, rule := range ignore.children {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			member, ok := v[part.key]
			if part.isIndex || !ok {
				continue
			}
			if rule.whole {
				delete(v, part.key)
				continue
			}
			pruned, err := omitDiffPaths(ctx, member, rule)
			if err != nil {
				return nil, err
			}
			v[part.key] = pruned
		}
	case []any:
		kept := v[:0]
		for i, member := range v {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			rule := ignore.child(diffSegment{index: i, isIndex: true})
			if rule != nil && rule.whole {
				continue
			}
			pruned, err := omitDiffPaths(ctx, member, rule)
			if err != nil {
				return nil, err
			}
			kept = append(kept, pruned)
		}
		return kept, nil
	}
	return value, nil
}
