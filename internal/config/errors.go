package config

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// ValidationError describes a single config syntax or validation error with its
// source location.
type ValidationError struct {
	File    string
	Line    int
	Field   string
	Message string
}

// Error formats the error as file:line: field: message, escaping control and
// bidi characters so untrusted YAML cannot inject terminal escapes.
func (e ValidationError) Error() string {
	loc := sanitizeOutput(e.File)
	if e.Line > 0 {
		loc = fmt.Sprintf("%s:%d", loc, e.Line)
	}
	msg := sanitizeOutput(e.Message)
	if e.Field != "" {
		return fmt.Sprintf("%s: %s: %s", loc, sanitizeOutput(e.Field), msg)
	}
	return fmt.Sprintf("%s: %s", loc, msg)
}

// ValidationErrors holds one or more config validation errors returned by Load
// or Parse.
type ValidationErrors []ValidationError

// Error joins all validation errors onto separate lines.
func (e ValidationErrors) Error() string {
	lines := make([]string, len(e))
	for i, ve := range e {
		lines[i] = ve.Error()
	}
	return strings.Join(lines, "\n")
}

func yamlErrorToValidationErrors(file string, data []byte, err error) ValidationErrors {
	var loadErrs *yaml.LoadErrors
	if errors.As(err, &loadErrs) {
		errs := make(ValidationErrors, 0, len(loadErrs.Errors))
		for _, le := range loadErrs.Errors {
			errs = append(errs, loadErrorToValidationError(file, data, le))
		}
		return errs
	}
	var loadErr *yaml.LoadError
	if errors.As(err, &loadErr) {
		return ValidationErrors{loadErrorToValidationError(file, data, loadErr)}
	}
	return ValidationErrors{{File: file, Message: formatYAMLMessage(err.Error())}}
}

// loadErrorToValidationError derives a 1-based line from Mark.Index when
// go-yaml reader errors omit Mark.Line.
func loadErrorToValidationError(file string, data []byte, le *yaml.LoadError) ValidationError {
	line := le.Mark.Line
	if line == 0 && le.Mark.Index > 0 {
		idx := min(le.Mark.Index, len(data))
		line = bytes.Count(data[:idx], []byte("\n")) + 1
	}
	return ValidationError{
		File:    file,
		Line:    line,
		Message: formatYAMLMessage(le.Message),
	}
}

// formatYAMLMessage replaces internal go-yaml wording with actionable hints.
func formatYAMLMessage(raw string) string {
	msg := strings.TrimPrefix(raw, "yaml: ")
	switch {
	case strings.Contains(msg, "no documents in stream"):
		return "config file is empty; expected a YAML mapping with version: 1"
	case strings.Contains(msg, "expected single document"):
		return "only one YAML document is allowed; remove extra '---' separators"
	default:
		return msg
	}
}

func hasUnsafeChars(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, isUnsafeRune)
}

func sanitizeOutput(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isUnsafeRune(r) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isUnsafeRune matches control characters, Unicode bidi controls, and Unicode
// line/paragraph separators (U+2028, U+2029).
func isUnsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) ||
		r == '\u2028' || r == '\u2029'
}
