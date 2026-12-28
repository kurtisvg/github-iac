package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// GitHub refuses to load CODEOWNERS files of 3 MB or larger.
const maxCodeownersSize = 3 * 1024 * 1024

// GitHub checks these locations in order and uses only the first match.
var codeownersCandidates = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"}

var (
	githubUserPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9]){0,38}$`)
	githubTeamPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

type codeownersRule struct {
	line    int
	pattern string
	owners  []string
}

// CheckCodeowners verifies that the repository's effective CODEOWNERS file
// assigns at least one valid owner to every path in paths and to the active
// CODEOWNERS file itself. Each path may be relative to repoRoot or an absolute
// path inside repoRoot.
func CheckCodeowners(repoRoot string, paths ...string) error {
	file, data, valErr, err := findCodeowners(repoRoot)
	if err != nil {
		return err
	}
	if valErr != nil {
		return ValidationErrors{*valErr}
	}

	rules, valErrs := parseCodeowners(file, data)
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolve repository root: %w", err)
	}

	targets := make([]string, 0, len(paths)+1)
	seen := make(map[string]bool, len(paths)+1)
	for _, p := range paths {
		norm, pathErr := normalizeRepoPath(absRoot, p)
		if pathErr != nil {
			valErrs = append(valErrs, *pathErr)
			continue
		}
		if !seen[norm] {
			seen[norm] = true
			targets = append(targets, norm)
		}
	}
	if !seen[file] {
		targets = append(targets, file)
	}

	for _, target := range targets {
		if covErr := checkPathCoverage(file, rules, target); covErr != nil {
			valErrs = append(valErrs, *covErr)
		}
	}
	if len(valErrs) > 0 {
		return valErrs
	}
	return nil
}

func findCodeowners(repoRoot string) (string, []byte, *ValidationError, error) {
	for _, cand := range codeownersCandidates {
		full := filepath.Join(repoRoot, filepath.FromSlash(cand))
		info, err := os.Lstat(full)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, nil, fmt.Errorf("stat %s: %w", cand, err)
		}
		if !info.Mode().IsRegular() {
			return "", nil, &ValidationError{File: cand, Message: "CODEOWNERS must be a regular file"}, nil
		}

		f, err := os.Open(full)
		if err != nil {
			return "", nil, nil, fmt.Errorf("read %s: %w", cand, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(f, maxCodeownersSize))
		_ = f.Close()
		if readErr != nil {
			return "", nil, nil, fmt.Errorf("read %s: %w", cand, readErr)
		}
		if len(data) >= maxCodeownersSize {
			return "", nil, &ValidationError{File: cand, Message: "CODEOWNERS file must be smaller than 3 MB"}, nil
		}
		return cand, data, nil, nil
	}
	return "", nil, &ValidationError{
		File:    "CODEOWNERS",
		Message: "no CODEOWNERS file found (checked .github/CODEOWNERS, CODEOWNERS, docs/CODEOWNERS)",
	}, nil
}

func normalizeRepoPath(absRoot, raw string) (string, *ValidationError) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &ValidationError{File: raw, Message: "path must not be empty"}
	}
	absTarget := filepath.Join(absRoot, trimmed)
	if filepath.IsAbs(trimmed) {
		absTarget = filepath.Clean(trimmed)
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	rel = filepath.ToSlash(rel)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return "", &ValidationError{File: filepath.ToSlash(trimmed), Message: "path must be inside the repository root"}
	}
	return rel, nil
}

func parseCodeowners(file string, data []byte) ([]codeownersRule, ValidationErrors) {
	var rules []codeownersRule
	var valErrs ValidationErrors
	addErr := func(line int, msg string) {
		valErrs = append(valErrs, ValidationError{File: file, Line: line, Message: msg})
	}

	for i, rawLine := range strings.Split(string(data), "\n") {
		lineNum := i + 1
		line := strings.TrimLeft(strings.TrimRight(rawLine, "\r"), " \t")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		pattern, rest, ok := splitCodeownersPattern(line)
		if !ok {
			addErr(lineNum, "trailing backslash in CODEOWNERS pattern")
			continue
		}
		if msg := validateCodeownersPattern(pattern); msg != "" {
			addErr(lineNum, msg)
			continue
		}

		var owners []string
		invalidOwner := false
		for _, tok := range strings.Fields(rest) {
			if strings.HasPrefix(tok, "#") {
				break
			}
			if !isValidCodeownersOwner(tok) {
				addErr(lineNum, fmt.Sprintf("invalid CODEOWNERS owner %q", tok))
				invalidOwner = true
				continue
			}
			owners = append(owners, tok)
		}
		if !invalidOwner {
			rules = append(rules, codeownersRule{line: lineNum, pattern: pattern, owners: owners})
		}
	}
	return rules, valErrs
}

func splitCodeownersPattern(line string) (string, string, bool) {
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' {
			if i+1 >= len(line) {
				return "", "", false
			}
			if line[i+1] == ' ' {
				b.WriteByte(' ')
			} else {
				b.WriteString(line[i : i+2])
			}
			i++
			continue
		}
		if line[i] == ' ' || line[i] == '\t' {
			return b.String(), line[i:], true
		}
		b.WriteByte(line[i])
	}
	return b.String(), "", true
}

func validateCodeownersPattern(pattern string) string {
	switch {
	case strings.HasPrefix(pattern, `\#`):
		return "escaped leading '#' is not supported in CODEOWNERS"
	case strings.HasPrefix(pattern, "!"):
		return "negation pattern '!' is not supported in CODEOWNERS"
	case strings.ContainsAny(pattern, "[]"):
		return "character ranges '[...]' are not supported in CODEOWNERS"
	case strings.Trim(pattern, "/") == "":
		return fmt.Sprintf("invalid CODEOWNERS pattern %q", pattern)
	default:
		return ""
	}
}

func isValidCodeownersOwner(token string) bool {
	if strings.HasPrefix(token, "@") {
		name := token[1:]
		if org, team, hasSlash := strings.Cut(name, "/"); hasSlash {
			return githubUserPattern.MatchString(org) && githubTeamPattern.MatchString(team)
		}
		return githubUserPattern.MatchString(name)
	}
	if !strings.Contains(token, "@") || hasUnsafeChars(token) {
		return false
	}
	addr, err := mail.ParseAddress(token)
	if err != nil || addr.Name != "" || addr.Address != token {
		return false
	}
	_, domain, _ := strings.Cut(token, "@")
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func checkPathCoverage(file string, rules []codeownersRule, target string) *ValidationError {
	matched, lastLine := false, 0
	var owners []string
	for _, r := range rules {
		if matchCodeownersPattern(r.pattern, target) {
			matched, owners, lastLine = true, r.owners, r.line
		}
	}
	if !matched {
		return &ValidationError{File: file, Message: fmt.Sprintf("no CODEOWNERS rule assigns an owner to %q", target)}
	}
	if len(owners) == 0 {
		return &ValidationError{File: file, Line: lastLine, Message: fmt.Sprintf("CODEOWNERS rule clears ownership for %q", target)}
	}
	return nil
}

func matchCodeownersPattern(pattern, target string) bool {
	dirOnly := strings.HasSuffix(pattern, "/")
	trimmed := strings.TrimSuffix(pattern, "/")
	anchored := strings.HasPrefix(pattern, "/") || strings.Contains(trimmed, "/")
	patSegs := strings.Split(strings.TrimPrefix(trimmed, "/"), "/")
	if !anchored {
		patSegs = append([]string{"**"}, patSegs...)
	}

	targetSegs := strings.Split(target, "/")
	if !dirOnly && matchWildcard(patSegs, targetSegs, "**", matchSegment) {
		return true
	}
	// Trailing-slash rules and literal directory rules without a trailing slash
	// (such as /apps/github or **/logs) match files inside that directory.
	if dirOnly || !strings.ContainsAny(patSegs[len(patSegs)-1], "*?") {
		for i := 1; i < len(targetSegs); i++ {
			if matchWildcard(patSegs, targetSegs[:i], "**", matchSegment) {
				return true
			}
		}
	}
	return false
}

func matchSegment(pat, seg string) bool {
	return matchWildcard([]rune(pat), []rune(seg), '*', func(p, s rune) bool { return p == '?' || p == s })
}

// matchWildcard matches items against pat using a multi-element star token and
// an element-equality predicate in O(len(pat)*len(items)) worst-case time.
func matchWildcard[T comparable](pat, items []T, star T, eq func(T, T) bool) bool {
	pi, si, starPat, starItem := 0, 0, -1, 0
	for si < len(items) {
		switch {
		case pi < len(pat) && pat[pi] == star:
			starPat, starItem = pi, si
			pi++
		case pi < len(pat) && eq(pat[pi], items[si]):
			pi++
			si++
		case starPat != -1:
			starItem++
			pi, si = starPat+1, starItem
		default:
			return false
		}
	}
	for pi < len(pat) && pat[pi] == star {
		pi++
	}
	return pi == len(pat)
}
