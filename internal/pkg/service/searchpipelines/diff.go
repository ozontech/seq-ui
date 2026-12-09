package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
)

type diffCommand struct {
	stepRef
	pairs         []diffPair
	contextFields []string
}

type diffPair struct {
	Name          string   `json:"name"`
	Left          string   `json:"left"`
	Right         string   `json:"right"`
	Mode          *string  `json:"mode"`
	LeftEncoding  *string  `json:"left_encoding"`
	RightEncoding *string  `json:"right_encoding"`
	IncludePaths  []string `json:"include_paths"`
	IgnorePaths   []string `json:"ignore_paths"`

	nameToken string
	include   *diffPaths
	ignore    *diffPaths
}

func prepareDiff(params map[string]string) (diffCommand, error) {
	var cmd diffCommand
	if err := decodeParams(params, map[string]any{
		"source":         &cmd.stepRef,
		"pairs":          &cmd.pairs,
		"context_fields": &cmd.contextFields,
	}, "source", "pairs"); err != nil {
		return cmd, err
	}
	if len(cmd.pairs) == 0 {
		return cmd, errors.New("diff requires at least one field pair")
	}
	names := make(map[string]bool, len(cmd.pairs))
	for i := range cmd.pairs {
		p := &cmd.pairs[i]
		if p.Name == "" || names[p.Name] {
			return cmd, fmt.Errorf("invalid or duplicate diff pair name %q", p.Name)
		}
		names[p.Name] = true
		if err := p.prepare(); err != nil {
			return cmd, fmt.Errorf("pair %q: %w", p.Name, err)
		}
	}
	fields := make(map[string]bool, len(cmd.contextFields))
	for _, field := range cmd.contextFields {
		if !validField(field) || fields[field] {
			return cmd, fmt.Errorf("invalid or duplicate context field %q", field)
		}
		fields[field] = true
	}
	return cmd, nil
}

func (p *diffPair) prepare() error {
	if !validField(p.Left) || !validField(p.Right) {
		return errors.New("left and right must be field names")
	}
	if p.Mode == nil {
		return validationError("MISSING_PARAMETER", "diff pair requires mode")
	}
	p.nameToken = quoteDiffString(p.Name)
	switch *p.Mode {
	case "value":
		if p.LeftEncoding != nil || p.RightEncoding != nil || p.IncludePaths != nil || p.IgnorePaths != nil {
			return errors.New("encodings and paths require json mode")
		}
		return nil
	case "json":
	default:
		return fmt.Errorf("unknown diff mode %q", *p.Mode)
	}
	for _, enc := range []*string{p.LeftEncoding, p.RightEncoding} {
		if enc != nil && *enc != "token" && *enc != "string" {
			return fmt.Errorf("unknown JSON encoding %q", *enc)
		}
	}
	var err error
	p.include, err = compileDiffPaths(p.IncludePaths)
	if err != nil {
		return fmt.Errorf("include_paths: %w", err)
	}
	p.ignore, err = compileDiffPaths(p.IgnorePaths)
	if err != nil {
		return fmt.Errorf("ignore_paths: %w", err)
	}
	return nil
}

func (c diffCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	input := c.sourceTable(run, summary)
	diffFields := []string{"diff.left", "diff.pair", "diff.path", "diff.right", "diff.type"}
	for _, field := range c.contextFields {
		if slices.Contains(diffFields, field) {
			return Table{}, fieldCollision("diff", field)
		}
	}
	fields := slices.Concat(diffFields, c.contextFields)
	slices.Sort(fields)
	d := rowDiff{out: Table{Fields: fields, Rows: []Row{}}, contextFields: c.contextFields}
	for _, row := range input.Rows {
		d.source = row
		for i := range c.pairs {
			if err := ctx.Err(); err != nil {
				return Table{}, err
			}
			d.pair = &c.pairs[i]
			if *d.pair.Mode == "value" {
				d.compareValue()
			} else if err := d.compareJSON(ctx); err != nil {
				return Table{}, err
			}
		}
	}
	return d.out, nil
}

type rowDiff struct {
	out           Table
	contextFields []string
	source        Row
	pair          *diffPair
	path          diffPath
	jsonOptions   json.Options
}

func (d *rowDiff) compareValue() {
	left, hasLeft := d.source.Data[d.pair.Left]
	right, hasRight := d.source.Data[d.pair.Right]
	var kind string
	switch {
	case hasLeft == hasRight && left == right:
		return
	case !hasLeft:
		kind = "missing_left"
	case !hasRight:
		kind = "missing_right"
	default:
		kind = "changed"
	}
	data := d.add("$", kind)
	if hasLeft {
		data["diff.left"] = left
	}
	if hasRight {
		data["diff.right"] = right
	}
}

func (d *rowDiff) add(path, kind string) map[string]string {
	data := make(map[string]string, 5+len(d.contextFields))
	data["diff.pair"] = d.pair.nameToken
	data["diff.path"] = quoteDiffString(path)
	data["diff.type"] = quoteDiffString(kind)
	for _, field := range d.contextFields {
		if raw, ok := d.source.Data[field]; ok {
			data[field] = raw
		}
	}
	d.out.Rows = append(d.out.Rows, Row{Data: data, SourceEventIDs: d.source.SourceEventIDs})
	return data
}

func quoteDiffString(s string) string {
	// Names, paths and kinds contain valid UTF-8 from the JSON decoder or the command.
	quoted, _ := jsontext.AppendQuote(nil, s)
	return string(quoted)
}
