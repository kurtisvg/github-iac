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
	if len(raw) > 0 {
		return config.RulesetRulesConfig{}, fmt.Errorf("ruleset %q: unsupported rule type %q", name, raw[0].Type)
	}
	return config.RulesetRulesConfig{}, nil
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
	for _, name := range slices.Sorted(maps.Keys(desired)) {
		if err := config.ValidateRulesetName(name); err != nil {
			return nil, nil, nil, err
		}
		if err := desired[name].Validate(); err != nil {
			return nil, nil, nil, fmt.Errorf("ruleset %q: %w", name, err)
		}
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
	for _, name := range slices.Sorted(maps.Keys(desired)) {
		want := desired[name]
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
			payload, err := encodeRuleset(name, want)
			if err != nil {
				return nil, nil, nil, err
			}
			changes = append(changes, Change{Resource: "ruleset", Name: name, Kind: ChangeUpdate, Summary: summary})
			ops = append(ops, rulesetOp{kind: ChangeUpdate, id: existing.id, name: name, desired: want, payload: payload})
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
	return rulesetResponse{
		Name:         name,
		Target:       cfg.Type.String(),
		Enforcement:  cfg.Enforcement.String(),
		BypassActors: []json.RawMessage{},
		Conditions:   conds,
		Rules:        []ruleResponse{},
	}, nil
}
