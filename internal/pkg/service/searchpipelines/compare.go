package searchpipelines

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type comparisonMode string

const (
	stringMode comparisonMode = "string"
	numberMode comparisonMode = "number"
	timeMode   comparisonMode = "time"
)

func (m comparisonMode) valid() bool {
	return m == stringMode || m == numberMode || m == timeMode
}

type comparisonColumn struct {
	Column string         `json:"column"`
	Mode   comparisonMode `json:"mode"`
}

func validField(name string) bool {
	return name != "" && !strings.ContainsRune(name, 0) &&
		(!strings.HasPrefix(name, "__event.") || name == "__event.id" || name == "__event.time")
}

func (c comparisonColumn) validate() error {
	if !validField(c.Column) {
		return fmt.Errorf("invalid column %q", c.Column)
	}
	if !c.Mode.valid() {
		return fmt.Errorf("column %q requires a string, number, or time mode", c.Column)
	}
	return nil
}

type comparisonValue struct {
	text   string
	number *big.Rat
	time   time.Time
	null   bool
}

func nullToken(raw string) bool {
	return strings.Trim(raw, " \t\n\r") == "null"
}

func (m comparisonMode) parse(raw string) (comparisonValue, bool) {
	trimmed := strings.Trim(raw, " \t\n\r")
	token := jsontext.Value(trimmed)
	var v comparisonValue
	switch m {
	case stringMode:
		if token.Kind() == jsontext.KindString && json.Unmarshal(token, &v.text) == nil {
			return v, true
		}
		if !token.IsValid() {
			v.text = raw
			return v, true
		}
	case numberMode:
		number := trimmed
		if token.Kind() == jsontext.KindString {
			if err := json.Unmarshal(token, &number); err != nil {
				return v, false
			}
		}
		var ok bool
		v.number, ok = parseDecimal(number)
		return v, ok
	case timeMode:
		if token.Kind() == jsontext.KindString && json.Unmarshal(token, &v.time) == nil {
			v.time = v.time.UTC()
			return v, v.time.Year() >= 1 && v.time.Year() <= 9999
		}
	}
	return v, false
}

func parseDecimal(s string) (*big.Rat, bool) {
	token := jsontext.Value(s)
	if token.Kind() != jsontext.KindNumber || strings.Trim(s, " \t\n\r") != s || !token.IsValid() {
		return nil, false
	}
	mantissa := strings.TrimPrefix(s, "-")
	if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
		exponent, err := strconv.Atoi(mantissa[i+1:])
		if err != nil || exponent < -308 || exponent > 308 {
			return nil, false
		}
		mantissa = mantissa[:i]
	}
	if len(mantissa)-strings.Count(mantissa, ".") > 128 {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

func (m comparisonMode) compare(a, b comparisonValue) int {
	switch m {
	case numberMode:
		return a.number.Cmp(b.number)
	case timeMode:
		return a.time.Compare(b.time)
	default:
		return cmp.Compare(a.text, b.text)
	}
}

func invalidFieldValue(command, field string) *ExecutionError {
	return &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{
		"command": command,
		"field":   field,
		"reason":  "invalid_value",
	}}
}
