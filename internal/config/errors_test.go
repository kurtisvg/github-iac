package config

import (
	"errors"
	"testing"
)

func TestValidationErrorsFormatting(t *testing.T) {
	t.Parallel()

	errs := ValidationErrors{
		{File: "a.yaml", Line: 3, Field: "f\u200f", Message: "bad \x1b[31m"},
		{File: "a.yaml", Message: "empty"},
	}
	want := "a.yaml:3: f\\u200f: bad \\x1b[31m\na.yaml: empty"
	if got := errs.Error(); got != want {
		t.Errorf("ValidationErrors.Error() = %q, want %q", got, want)
	}

	fallback := yamlErrorToValidationErrors("a.yaml", nil, errors.New("yaml: boom"))
	if len(fallback) != 1 || fallback[0].Error() != "a.yaml: boom" {
		t.Errorf("fallback = %v, want 'a.yaml: boom'", fallback)
	}
}

func TestHasUnsafeCharsInvalidUTF8(t *testing.T) {
	t.Parallel()

	if !hasUnsafeChars(string([]byte{0xff, 0xfe})) {
		t.Fatal("expected invalid UTF-8 to be rejected")
	}
}
