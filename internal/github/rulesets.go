package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kurtisvg/github-iac/internal/config"
)

type rulesetSummaryResponse struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Target     string `json:"target"`
	SourceType string `json:"source_type"`
}

type rulesetResponse struct {
	ID           int64             `json:"id,omitempty"`
	Name         string            `json:"name"`
	SourceType   string            `json:"source_type,omitempty"`
	Target       string            `json:"target"`
	Enforcement  string            `json:"enforcement"`
	BypassActors []json.RawMessage `json:"bypass_actors"`
	Conditions   json.RawMessage   `json:"conditions"`
	Rules        []ruleResponse    `json:"rules"`
}

type rulesetConditionsResponse struct {
	RefName *refNameConditionResponse `json:"ref_name"`
}

type refNameConditionResponse struct {
	Include []string `json:"include"`
	Exclude []string `json:"exclude"`
}

type ruleResponse struct {
	Type       string          `json:"type"`
	Parameters json.RawMessage `json:"parameters,omitempty"`
}

type liveRuleset struct {
	id  int64
	cfg config.RulesetConfig
}

type rulesetOp struct {
	kind    ChangeKind
	id      int64
	name    string
	desired config.RulesetConfig
	payload rulesetResponse
}

func (c *Client) listRulesets(ctx context.Context) ([]rulesetSummaryResponse, error) {
	return getPaginated[rulesetSummaryResponse](
		ctx, c, "/repos/"+c.repo.String()+"/rulesets", url.Values{"includes_parents": {"false"}},
	)
}

func (c *Client) getRuleset(ctx context.Context, id int64) (rulesetResponse, error) {
	path := fmt.Sprintf("/repos/%s/rulesets/%d", c.repo, id)
	return requestJSON[rulesetResponse](ctx, c, http.MethodGet, path, url.Values{"includes_parents": {"false"}}, nil)
}

func (c *Client) createRuleset(ctx context.Context, payload rulesetResponse) (rulesetResponse, error) {
	return requestJSON[rulesetResponse](ctx, c, http.MethodPost, "/repos/"+c.repo.String()+"/rulesets", nil, payload)
}

func (c *Client) updateRuleset(ctx context.Context, id int64, payload rulesetResponse) (rulesetResponse, error) {
	path := fmt.Sprintf("/repos/%s/rulesets/%d", c.repo, id)
	return requestJSON[rulesetResponse](ctx, c, http.MethodPut, path, nil, payload)
}

func (c *Client) deleteRuleset(ctx context.Context, id int64) error {
	path := fmt.Sprintf("/repos/%s/rulesets/%d", c.repo, id)
	body, err := c.makeRequest(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return err
	}
	if len(body) != 0 {
		return fmt.Errorf("github DELETE %s: expected empty response body", path)
	}
	return nil
}

func (c *Client) applyRulesets(ctx context.Context, ops []rulesetOp, liveIDs []int64) error {
	basePath := "/repos/" + c.repo.String() + "/rulesets"
	reservedIDs := make(map[int64]bool, len(liveIDs)+len(ops))
	for _, id := range liveIDs {
		if id > 0 {
			reservedIDs[id] = true
		}
	}
	for _, op := range ops {
		if op.id > 0 {
			reservedIDs[op.id] = true
		}
	}
	for _, op := range ops {
		switch op.kind {
		case ChangeCreate:
			resp, err := c.createRuleset(ctx, op.payload)
			if err != nil {
				return err
			}
			if err := verifyRulesetResponse(http.MethodPost, basePath, 0, op, resp); err != nil {
				return err
			}
			if reservedIDs[resp.ID] {
				return fmt.Errorf("github POST %s: response reused existing ruleset ID %d for %q", basePath, resp.ID, op.name)
			}
			reservedIDs[resp.ID] = true
		case ChangeUpdate:
			resp, err := c.updateRuleset(ctx, op.id, op.payload)
			if err != nil {
				return err
			}
			path := fmt.Sprintf("%s/%d", basePath, op.id)
			if err := verifyRulesetResponse(http.MethodPut, path, op.id, op, resp); err != nil {
				return err
			}
		case ChangeDelete:
			if err := c.deleteRuleset(ctx, op.id); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported ruleset action %q", op.kind)
		}
	}
	return nil
}

func verifyRulesetResponse(method, path string, wantID int64, op rulesetOp, resp rulesetResponse) error {
	if resp.ID <= 0 || resp.Name != op.name || (wantID > 0 && resp.ID != wantID) {
		return fmt.Errorf("github %s %s: response identity (%d, %q) does not match ruleset %q", method, path, resp.ID, resp.Name, op.name)
	}
	actual, err := parseRuleset(resp)
	if err != nil {
		return fmt.Errorf("github %s %s: %w", method, path, err)
	}
	if summary, changed := diffRuleset(actual, op.desired); changed {
		return fmt.Errorf("github %s %s: applied ruleset %q still differs (%s)", method, path, op.name, summary)
	}
	return nil
}

func (c *Client) exportRulesets(ctx context.Context) (*config.Rulesets, error) {
	live, err := c.fetchRulesets(ctx)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && !apiErr.rateLimited &&
			apiErr.status == http.StatusForbidden && isRulesetsUpgradeRequired(apiErr.message) {
			return nil, nil
		}
		return nil, fmt.Errorf("export %s: rulesets: %w", c.repo, err)
	}
	out := make(config.Rulesets, len(live))
	for name, rs := range live {
		out[name] = rs.cfg
	}
	return &out, nil
}

func isRulesetsUpgradeRequired(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "upgrade to github") || strings.Contains(lower, "make this repository public")
}

func (c *Client) fetchRulesets(ctx context.Context) (map[string]liveRuleset, error) {
	summaries, err := c.listRulesets(ctx)
	if err != nil {
		return nil, err
	}
	return c.hydrateRulesets(ctx, summaries)
}

func (c *Client) hydrateRulesets(ctx context.Context, summaries []rulesetSummaryResponse) (map[string]liveRuleset, error) {
	seenIDs := make(map[int64]bool, len(summaries))
	seenNames := make(map[string]bool, len(summaries))
	toHydrate := make([]rulesetSummaryResponse, 0, len(summaries))
	for _, s := range summaries {
		switch s.SourceType {
		case "Organization", "Enterprise":
			continue
		case "Repository":
		default:
			return nil, fmt.Errorf("ruleset %q: unsupported source_type %q", s.Name, s.SourceType)
		}
		if s.ID <= 0 || s.Name == "" {
			return nil, fmt.Errorf("invalid live ruleset summary: id=%d name=%q", s.ID, s.Name)
		}
		if seenIDs[s.ID] {
			return nil, fmt.Errorf("duplicate live ruleset ID %d", s.ID)
		}
		seenIDs[s.ID] = true
		if seenNames[s.Name] {
			return nil, fmt.Errorf("duplicate live ruleset %q", s.Name)
		}
		seenNames[s.Name] = true
		if _, err := config.ParseRulesetType(s.Target); err != nil {
			return nil, fmt.Errorf("ruleset %q: %w", s.Name, err)
		}
		toHydrate = append(toHydrate, s)
	}
	out := make(map[string]liveRuleset, len(toHydrate))
	for _, s := range toHydrate {
		detail, err := c.getRuleset(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		if detail.ID != s.ID || detail.Name != s.Name || detail.Target != s.Target {
			return nil, fmt.Errorf(
				"ruleset hydration mismatch: summary (%d, %q, %q) != detail (%d, %q, %q)",
				s.ID, s.Name, s.Target, detail.ID, detail.Name, detail.Target,
			)
		}
		cfg, err := parseRuleset(detail)
		if err != nil {
			return nil, err
		}
		out[s.Name] = liveRuleset{id: s.ID, cfg: cfg}
	}
	return out, nil
}

func parseRuleset(resp rulesetResponse) (config.RulesetConfig, error) {
	if err := config.ValidateRulesetName(resp.Name); err != nil {
		return config.RulesetConfig{}, fmt.Errorf("invalid live ruleset name %q: %w", resp.Name, err)
	}
	if resp.SourceType != "" && resp.SourceType != "Repository" {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: unexpected source_type %q", resp.Name, resp.SourceType)
	}
	rsType, err := config.ParseRulesetType(resp.Target)
	if err != nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: %w", resp.Name, err)
	}
	enforcement, err := config.ParseRulesetEnforcement(resp.Enforcement)
	if err != nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: %w", resp.Name, err)
	}
	if resp.BypassActors == nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: response omitted bypass_actors (token may lack Administration: Read and write)", resp.Name)
	}
	if len(resp.BypassActors) > 0 {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: unsupported non-empty bypass_actors", resp.Name)
	}
	if len(bytes.TrimSpace(resp.Conditions)) == 0 || bytes.Equal(bytes.TrimSpace(resp.Conditions), []byte("null")) {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: response omitted conditions", resp.Name)
	}
	var conds rulesetConditionsResponse
	if err := decodeStrictJSON(resp.Conditions, &conds); err != nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: unsupported conditions: %w", resp.Name, err)
	}
	if conds.RefName == nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: response omitted conditions.ref_name", resp.Name)
	}
	include, err := parseBranchRefs(resp.Name, conds.RefName.Include)
	if err != nil {
		return config.RulesetConfig{}, err
	}
	exclude, err := parseBranchRefs(resp.Name, conds.RefName.Exclude)
	if err != nil {
		return config.RulesetConfig{}, err
	}
	rules, err := parseBranchRules(resp.Name, resp.Rules)
	if err != nil {
		return config.RulesetConfig{}, err
	}
	cfg := config.RulesetConfig{
		Type:        rsType,
		Enforcement: enforcement,
		Include:     include,
		Exclude:     exclude,
		Rules:       rules,
	}
	if err := cfg.Validate(); err != nil {
		return config.RulesetConfig{}, fmt.Errorf("ruleset %q: %w", resp.Name, err)
	}
	return cfg, nil
}

func parseBranchRules(name string, raw []ruleResponse) (config.RulesetRulesConfig, error) {
	var out config.RulesetRulesConfig
	seen := make(map[string]bool, len(raw))
	for _, r := range raw {
		if seen[r.Type] {
			return config.RulesetRulesConfig{}, fmt.Errorf("ruleset %q: duplicate rule type %q", name, r.Type)
		}
		seen[r.Type] = true
		switch r.Type {
		case "creation", "deletion", "non_fast_forward", "required_linear_history":
			if hasNonNullJSON(r.Parameters) {
				return config.RulesetRulesConfig{}, fmt.Errorf("ruleset %q: unexpected parameters on rule %q", name, r.Type)
			}
			switch r.Type {
			case "creation":
				out.RestrictCreate = true
			case "deletion":
				out.RestrictDelete = true
			case "non_fast_forward":
				out.RestrictForcePush = true
			case "required_linear_history":
				out.RequireLinearHistory = true
			}
		case "pull_request":
			pr, err := parsePullRequestRule(name, r.Parameters)
			if err != nil {
				return config.RulesetRulesConfig{}, err
			}
			out.PullRequest = pr
		case "required_status_checks":
			sc, err := parseStatusChecksRule(name, r.Parameters)
			if err != nil {
				return config.RulesetRulesConfig{}, err
			}
			out.StatusChecks = sc
		default:
			return config.RulesetRulesConfig{}, fmt.Errorf("ruleset %q: unsupported rule type %q", name, r.Type)
		}
	}
	return out, nil
}

func hasNonNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func parseBranchRefs(name string, raw []string) (config.RefPatterns, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	const prefix = "refs/heads/"
	out := make(config.RefPatterns, 0, len(raw))
	for _, p := range raw {
		switch {
		case p == "~DEFAULT_BRANCH" || p == "~ALL":
			out = append(out, p)
		case strings.HasPrefix(p, prefix):
			trimmed := strings.TrimPrefix(p, prefix)
			if trimmed == "" {
				return nil, fmt.Errorf("ruleset %q: unsupported ref pattern %q", name, p)
			}
			if !strings.HasPrefix(trimmed, "refs/") && config.CanonicalBranchRef(trimmed) == p {
				out = append(out, trimmed)
			} else {
				out = append(out, p)
			}
		default:
			return nil, fmt.Errorf("ruleset %q: unsupported ref pattern %q", name, p)
		}
	}
	return out, nil
}

func decodeStrictJSON(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

func (c *Client) planRulesets(ctx context.Context, desired config.Rulesets) ([]Change, []rulesetOp, []int64, error) {
	resolved := make(config.Rulesets, len(desired))
	appCache := map[string]int64{}
	for _, name := range slices.Sorted(maps.Keys(desired)) {
		if err := config.ValidateRulesetName(name); err != nil {
			return nil, nil, nil, err
		}
		if err := desired[name].Validate(); err != nil {
			return nil, nil, nil, fmt.Errorf("ruleset %q: %w", name, err)
		}
		cfg, err := c.resolveRulesetApps(ctx, name, desired[name], appCache)
		if err != nil {
			return nil, nil, nil, err
		}
		resolved[name] = cfg
	}
	live, err := c.fetchRulesets(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	liveIDs := make([]int64, 0, len(live))
	for _, rs := range live {
		liveIDs = append(liveIDs, rs.id)
	}

	var changes []Change
	var ops []rulesetOp
	for _, name := range slices.Sorted(maps.Keys(resolved)) {
		want := resolved[name]
		existing, ok := live[name]
		if !ok {
			payload, err := encodeRuleset(name, want)
			if err != nil {
				return nil, nil, nil, err
			}
			changes = append(changes, Change{Resource: "ruleset", Name: name, Kind: ChangeCreate, Summary: fmt.Sprintf("%s (%s)", want.Type, want.Enforcement)})
			ops = append(ops, rulesetOp{kind: ChangeCreate, name: name, desired: want, payload: payload})
			continue
		}
		if summary, changed := diffRuleset(existing.cfg, want); changed {
			effective := carryForwardOptionalPR(existing.cfg, want)
			payload, err := encodeRuleset(name, effective)
			if err != nil {
				return nil, nil, nil, err
			}
			changes = append(changes, Change{Resource: "ruleset", Name: name, Kind: ChangeUpdate, Summary: summary})
			ops = append(ops, rulesetOp{kind: ChangeUpdate, id: existing.id, name: name, desired: effective, payload: payload})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(live)) {
		if _, keep := desired[name]; keep {
			continue
		}
		changes = append(changes, Change{Resource: "ruleset", Name: name, Kind: ChangeDelete, Summary: "remove branch ruleset"})
		ops = append(ops, rulesetOp{kind: ChangeDelete, id: live[name].id, name: name})
	}
	return changes, ops, liveIDs, nil
}

func diffRuleset(live, want config.RulesetConfig) (string, bool) {
	var diffs []string
	if live.Enforcement != want.Enforcement {
		diffs = append(diffs, fmt.Sprintf("enforcement %s -> %s", live.Enforcement, want.Enforcement))
	}
	if !normalizedRefsEqual(live.Include, want.Include) {
		diffs = append(diffs, "include")
	}
	if !normalizedRefsEqual(live.Exclude, want.Exclude) {
		diffs = append(diffs, "exclude")
	}
	if live.Rules.RestrictCreate != want.Rules.RestrictCreate {
		diffs = append(diffs, fmt.Sprintf("restrict_create %t -> %t", live.Rules.RestrictCreate, want.Rules.RestrictCreate))
	}
	if live.Rules.RestrictDelete != want.Rules.RestrictDelete {
		diffs = append(diffs, fmt.Sprintf("restrict_delete %t -> %t", live.Rules.RestrictDelete, want.Rules.RestrictDelete))
	}
	if live.Rules.RestrictForcePush != want.Rules.RestrictForcePush {
		diffs = append(diffs, fmt.Sprintf("restrict_force_push %t -> %t", live.Rules.RestrictForcePush, want.Rules.RestrictForcePush))
	}
	if live.Rules.RequireLinearHistory != want.Rules.RequireLinearHistory {
		diffs = append(diffs, fmt.Sprintf("require_linear_history %t -> %t", live.Rules.RequireLinearHistory, want.Rules.RequireLinearHistory))
	}
	diffs = append(diffs, diffPullRequestRule(live.Rules.PullRequest, want.Rules.PullRequest)...)
	diffs = append(diffs, diffStatusChecksRule(live.Rules.StatusChecks, want.Rules.StatusChecks)...)
	return strings.Join(diffs, ", "), len(diffs) > 0
}

func normalizedRefsEqual(a, b config.RefPatterns) bool {
	norm := func(ps config.RefPatterns) []string {
		out := make([]string, len(ps))
		for i, p := range ps {
			out[i] = config.CanonicalBranchRef(p)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

func encodeRuleset(name string, cfg config.RulesetConfig) (rulesetResponse, error) {
	include := make([]string, len(cfg.Include))
	for i, p := range cfg.Include {
		include[i] = config.CanonicalBranchRef(p)
	}
	exclude := make([]string, len(cfg.Exclude))
	for i, p := range cfg.Exclude {
		exclude[i] = config.CanonicalBranchRef(p)
	}
	conds, err := json.Marshal(rulesetConditionsResponse{
		RefName: &refNameConditionResponse{Include: include, Exclude: exclude},
	})
	if err != nil {
		return rulesetResponse{}, fmt.Errorf("encode ruleset %q conditions: %w", name, err)
	}
	rules := []ruleResponse{}
	if cfg.Rules.RestrictCreate {
		rules = append(rules, ruleResponse{Type: "creation"})
	}
	if cfg.Rules.RestrictDelete {
		rules = append(rules, ruleResponse{Type: "deletion"})
	}
	if cfg.Rules.RestrictForcePush {
		rules = append(rules, ruleResponse{Type: "non_fast_forward"})
	}
	if cfg.Rules.RequireLinearHistory {
		rules = append(rules, ruleResponse{Type: "required_linear_history"})
	}
	if cfg.Rules.PullRequest != nil {
		rule, err := encodePullRequestRule(cfg.Rules.PullRequest)
		if err != nil {
			return rulesetResponse{}, fmt.Errorf("encode ruleset %q pull_request: %w", name, err)
		}
		rules = append(rules, rule)
	}
	if cfg.Rules.StatusChecks != nil {
		rule, err := encodeStatusChecksRule(cfg.Rules.StatusChecks)
		if err != nil {
			return rulesetResponse{}, fmt.Errorf("encode ruleset %q status_checks: %w", name, err)
		}
		rules = append(rules, rule)
	}
	return rulesetResponse{
		Name:         name,
		Target:       cfg.Type.String(),
		Enforcement:  cfg.Enforcement.String(),
		BypassActors: []json.RawMessage{},
		Conditions:   conds,
		Rules:        rules,
	}, nil
}
