package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// assignment is one `knob = value` line of a config file.
type assignment struct {
	line  int
	knob  string
	value string
}

// parseFile reads config file text as assignments, in file order. Blank lines
// and lines that start with `#` carry no assignment.
func parseFile(text string) ([]assignment, error) {
	var assignments []assignment
	for index, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		number := index + 1
		knob, value, err := parseAssignment(line)
		if err != nil {
			return nil, atLine(number, err)
		}
		assignments = append(assignments, assignment{line: number, knob: knob, value: value})
	}
	return assignments, nil
}

// atLine puts the position in the config file in front of an error.
func atLine(number int, err error) error {
	return fmt.Errorf("config file line %d: %w", number, err)
}

// parseAssignment splits one line into its knob name and its raw file value.
func parseAssignment(line string) (string, string, error) {
	name, rawValue, found := strings.Cut(line, "=")
	if !found {
		return "", "", errors.New(`the line is not a "knob = value" pair`)
	}
	knob := strings.TrimSpace(name)
	if knob == "" {
		return "", "", errors.New("the line has no knob name")
	}
	return knob, strings.TrimSpace(rawValue), nil
}

// parseValue reads a value that is either a quoted string or a bare token.
func parseValue(raw string, allowBare bool) (string, error) {
	if !strings.HasPrefix(raw, `"`) {
		if !allowBare {
			return "", errors.New("text must be a double-quoted value")
		}
		return raw, nil
	}
	value, err := strconv.Unquote(raw)
	if err != nil {
		return "", errors.New("the value is not a valid quoted string")
	}
	return value, nil
}
