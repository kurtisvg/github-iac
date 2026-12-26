package github

import (
	"strings"
	"testing"
)

func TestParseRepo(t *testing.T) {
	t.Parallel()

	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		repo, err := ParseRepo("kurtis-vg/github_iac.v1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if repo.Owner != "kurtis-vg" || repo.Name != "github_iac.v1" || repo.String() != "kurtis-vg/github_iac.v1" {
			t.Fatalf("got %+v", repo)
		}
	})

	invalid := []struct {
		name, input, wantSubstr string
	}{
		{"empty", "", "expected owner/name"},
		{"missing slash", "kurtisvg", "expected owner/name"},
		{"extra slash", "a/b/c", "expected owner/name"},
		{"leading hyphen owner", "-bad/repo", "invalid repository owner"},
		{"trailing hyphen owner", "bad-/repo", "invalid repository owner"},
		{"owner with underscore", "bad_owner/repo", "invalid repository owner"},
		{"owner too long", strings.Repeat("a", 40) + "/repo", "invalid repository owner"},
		{"dot repo", "owner/.", "invalid repository name"},
		{"dotdot repo", "owner/..", "invalid repository name"},
		{"repo with space", "owner/bad repo", "invalid repository name"},
		{"repo too long", "owner/" + strings.Repeat("a", 101), "invalid repository name"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseRepo(tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("ParseRepo(%q) error = %v, want %q", tc.input, err, tc.wantSubstr)
			}
		})
	}
}
