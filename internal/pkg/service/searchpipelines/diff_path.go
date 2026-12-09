package searchpipelines

import (
	"cmp"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type diffSegment struct {
	key     string
	index   int
	isIndex bool
}

func compareDiffSegments(a, b diffSegment) int {
	switch {
	case a.isIndex && b.isIndex:
		return cmp.Compare(a.index, b.index)
	case a.isIndex:
		return 1
	case b.isIndex:
		return -1
	default:
		return cmp.Compare(a.key, b.key)
	}
}

type diffPath []diffSegment

var diffIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)

func parseDiffPath(path string) (diffPath, error) {
	if path == "$" {
		return nil, nil
	}
	if path == "" {
		return nil, fmt.Errorf("empty diff path")
	}
	var parts diffPath
	for rest := path; rest != ""; {
		if rest[0] == '[' {
			part, tail, ok := bracketSegment(rest[1:])
			if !ok {
				return nil, fmt.Errorf("invalid diff path %q", path)
			}
			parts = append(parts, part)
			rest = tail
			continue
		}
		if len(parts) != 0 {
			var ok bool
			if rest, ok = strings.CutPrefix(rest, "."); !ok {
				return nil, fmt.Errorf("invalid diff path %q", path)
			}
		}
		name := diffIdentifier.FindString(rest)
		if name == "" {
			return nil, fmt.Errorf("invalid diff path %q", path)
		}
		parts = append(parts, diffSegment{key: name})
		rest = rest[len(name):]
	}
	return parts, nil
}

func bracketSegment(s string) (diffSegment, string, bool) {
	if strings.HasPrefix(s, `"`) {
		dec := jsontext.NewDecoder(strings.NewReader(s))
		tok, err := dec.ReadToken()
		if err != nil {
			return diffSegment{}, "", false
		}
		tail, ok := strings.CutPrefix(s[dec.InputOffset():], "]")
		return diffSegment{key: tok.String()}, tail, ok
	}
	digits, tail, ok := strings.Cut(s, "]")
	if !ok || digits == "" || strings.TrimLeft(digits, "0123456789") != "" {
		return diffSegment{}, "", false
	}
	// A digit-only index that overflows saturates at MaxInt, outside every slice.
	index, _ := strconv.Atoi(digits)
	return diffSegment{index: index, isIndex: true}, tail, true
}

func (p diffPath) String() string {
	if len(p) == 0 {
		return "$"
	}
	var buf []byte
	for _, part := range p {
		switch {
		case part.isIndex:
			buf = append(buf, '[')
			buf = strconv.AppendInt(buf, int64(part.index), 10)
			buf = append(buf, ']')
		case part.key != "" && diffIdentifier.FindString(part.key) == part.key:
			if len(buf) != 0 {
				buf = append(buf, '.')
			}
			buf = append(buf, part.key...)
		default:
			buf = append(buf, '[')
			buf, _ = jsontext.AppendQuote(buf, part.key)
			buf = append(buf, ']')
		}
	}
	return string(buf)
}

type diffPaths struct {
	whole    bool
	children map[diffSegment]*diffPaths
	order    []diffSegment
}

func compileDiffPaths(paths []string) (*diffPaths, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	root := &diffPaths{}
	var branches []*diffPaths
	for _, path := range paths {
		parts, err := parseDiffPath(path)
		if err != nil {
			return nil, err
		}
		node := root
		for _, part := range parts {
			if node.children == nil {
				node.children = make(map[diffSegment]*diffPaths)
				branches = append(branches, node)
			}
			if node.children[part] == nil {
				node.children[part] = &diffPaths{}
			}
			node = node.children[part]
		}
		node.whole = true
	}
	for _, node := range branches {
		node.order = slices.SortedFunc(maps.Keys(node.children), compareDiffSegments)
	}
	return root, nil
}

func (p *diffPaths) child(part diffSegment) *diffPaths {
	if p == nil {
		return nil
	}
	return p.children[part]
}
