package searchpipelines

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"unicode/utf8"
)

type RunInputDefinition struct {
	Name        string
	Type        string
	Required    bool
	DefaultJSON *string
}

type runInput struct {
	typ   string
	value string
}

func referencedInput(inputs map[string]runInput, name, expectedType string) (runInput, error) {
	input, ok := inputs[name]
	if !ok {
		return input, validationError("INVALID_REFERENCE", "unknown run input %q", name)
	}
	if expectedType != "" && input.typ != expectedType {
		return input, validationError("INVALID_PARAMETER_TYPE", "run input %q must be declared as %s", name, expectedType)
	}
	if input.value == "" {
		return input, validationError("INVALID_INPUT", "missing referenced run input %q", name)
	}
	return input, nil
}

func resolveInputs(defs []RunInputDefinition, values map[string]string) (map[string]runInput, error) {
	inputs := make(map[string]runInput, len(defs))
	for _, def := range defs {
		if def.Name == "" || strings.ContainsRune(def.Name, 0) || !utf8.ValidString(def.Name) {
			return nil, validationError("INVALID_INPUT_DECLARATION", "invalid input name %q", def.Name)
		}
		if _, ok := inputs[def.Name]; ok {
			return nil, validationError("INVALID_INPUT_DECLARATION", "duplicate input %q", def.Name)
		}
		switch strings.TrimSuffix(def.Type, "_list") {
		case "string", "number", "timestamp", "boolean":
		default:
			return nil, validationError("INVALID_INPUT_DECLARATION", "unknown type %q for input %q", def.Type, def.Name)
		}

		input := runInput{typ: def.Type}
		var err error
		if def.DefaultJSON != nil {
			input.value, err = inputValue(def.Type, *def.DefaultJSON)
			if err != nil {
				return nil, validationError("INVALID_INPUT_DECLARATION", "default for %q: %w", def.Name, err)
			}
		}
		if raw, ok := values[def.Name]; ok {
			input.value, err = inputValue(def.Type, raw)
			if err != nil {
				return nil, validationError("INVALID_INPUT", "input %q: %w", def.Name, err)
			}
		}
		if def.Required && input.value == "" {
			return nil, validationError("INVALID_INPUT", "missing required input %q", def.Name)
		}
		inputs[def.Name] = input
	}
	for name := range values {
		if _, ok := inputs[name]; !ok {
			return nil, validationError("INVALID_INPUT", "unknown input %q", name)
		}
	}
	return inputs, nil
}

func inputValue(typ, raw string) (string, error) {
	value, err := parameterJSON(raw)
	if err != nil {
		return "", err
	}
	elem, list := strings.CutSuffix(typ, "_list")
	if list {
		var items []jsontext.Value
		if err := json.Unmarshal(value, &items); err != nil {
			return "", err
		}
		for _, item := range items {
			if !validInputScalar(elem, item) {
				return "", fmt.Errorf("expected a list of %s values", elem)
			}
		}
	} else if !validInputScalar(elem, value) {
		return "", fmt.Errorf("expected %s", elem)
	}
	return string(value), nil
}

func validInputScalar(typ string, value jsontext.Value) bool {
	switch typ {
	case "string":
		return value.Kind() == jsontext.KindString
	case "number":
		return value.Kind() == jsontext.KindNumber
	case "boolean":
		return value.Kind() == jsontext.KindTrue || value.Kind() == jsontext.KindFalse
	case "timestamp":
		_, ok := timeMode.parse(string(value))
		return ok
	default:
		return false
	}
}
