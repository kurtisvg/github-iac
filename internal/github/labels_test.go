package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurtisvg/github-iac/internal/config"
)

func TestPlanLabels(t *testing.T) {
	t.Parallel()

	repo := Repo{Owner: "kurtisvg", Name: "github-iac"}

	t.Run("plans creates, updates, unmanaged descriptions, and prunes in deterministic order", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/repos/kurtisvg/github-iac/labels" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`[
				{"name":"Bug","color":"d73a4a","description":"old"},
				{"name":"same","color":"0075CA","description":"unmanaged kept"},
				{"name":"stale","color":"cccccc","description":""}
			]`))
		}))
		defer srv.Close()

		c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}

		bugDesc := config.LabelDescription("Broken")
		cfg := config.Config{
			Version: 1,
			Labels: &config.LabelsConfig{
				"bug":     {Color: "d73a4a", Description: &bugDesc},
				"new-lbl": {Color: "0e8a16"},
				"same":    {Color: "0075ca"}, // omitted description leaves "unmanaged kept" untouched
			},
		}
		cs, err := c.Plan(context.Background(), cfg)
		if err != nil {
			t.Fatalf("Plan failed: %v", err)
		}
		if len(cs.Changes) != 3 {
			t.Fatalf("got %d changes, want 3:\n%v", len(cs.Changes), cs.Changes)
		}
		wantKinds := []ChangeKind{ChangeUpdate, ChangeCreate, ChangeDelete}
		for i, want := range wantKinds {
			if cs.Changes[i].Kind != want {
				t.Errorf("change[%d] kind = %s, want %s (%s)", i, cs.Changes[i].Kind, want, cs.Changes[i])
			}
		}
		if cs.Changes[0].String() != `~ label."bug": "Bug" (#d73a4a "old") -> "bug" (#d73a4a "Broken")` ||
			cs.Changes[1].String() != `+ label."new-lbl": #0e8a16 ""` ||
			cs.Changes[2].String() != `- label."stale": delete` {
			t.Errorf("unexpected diff lines:\n%v", cs.Changes)
		}
	})

	t.Run("fail-closed errors on dot segments and invalid live labels", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, body, wantSubstr string
		}{
			{"empty live name", `[{"name":"","color":"000000"}]`, "non-empty"},
			{"dot live name", `[{"name":".","color":"000000"}]`, "not allowed"},
			{"dotdot live name", `[{"name":"..","color":"000000"}]`, "not allowed"},
			{"duplicate live names", `[{"name":"Bug","color":"000000"},{"name":"bug","color":"ffffff"}]`, "duplicate live labels"},
			{"non-hex live color", `[{"name":"bug","color":"red"}]`, "invalid hex color"},
			{"unsafe live color", "[{\"name\":\"bug\",\"color\":\"\\u001b[31m\"}]", "invalid hex color"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				c, err := New("tok", repo, WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
				if err != nil {
					t.Fatal(err)
				}
				_, err = c.Plan(context.Background(), config.Config{
					Version: 1,
					Labels:  &config.LabelsConfig{},
				})
				if err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("got %v, want %q", err, tc.wantSubstr)
				}
			})
		}

		errSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer errSrv.Close()
		ec, _ := New("tok", repo, WithBaseURL(errSrv.URL), WithHTTPClient(errSrv.Client()))
		if _, err := ec.Plan(context.Background(), config.Config{Version: 1, Labels: &config.LabelsConfig{}}); err == nil {
			t.Fatal("expected API error")
		}
	})
}
