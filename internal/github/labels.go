package github

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kurtisvg/github-iac/internal/config"
)

type labelResponse struct {
	Name        string  `json:"name"`
	Color       string  `json:"color"`
	Description *string `json:"description"`
}

type labelCreatePayload struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

type labelUpdatePayload struct {
	NewName     string                   `json:"new_name,omitempty"`
	Color       string                   `json:"color"`
	Description *config.LabelDescription `json:"description,omitempty"`
}

type labelOp struct {
	kind        ChangeKind
	currentName string
	name        string
	color       string
	description *config.LabelDescription
}

type label struct {
	name        config.LabelName
	color       config.Color
	description string
}

func (c *Client) listLabels(ctx context.Context) ([]labelResponse, error) {
	return getPaginated[labelResponse](ctx, c, "/repos/"+c.repo.String()+"/labels", nil)
}

func parseLabel(l labelResponse) (label, error) {
	name, err := config.ParseLabelName(l.Name)
	if err != nil {
		return label{}, fmt.Errorf("invalid live label %q: %w", l.Name, err)
	}
	color, err := config.ParseHexColor(l.Color)
	if err != nil {
		return label{}, fmt.Errorf("label %q: %w", name, err)
	}
	return label{
		name:        name,
		color:       color,
		description: derefString(l.Description),
	}, nil
}

// fetchLabels loads and validates every live label from GitHub, rejecting
// invalid names (including "." and ".."), case-insensitive duplicates, and
// non-hex colors before planning or exporting.
func (c *Client) fetchLabels(ctx context.Context) (map[string]label, error) {
	raw, err := c.listLabels(ctx)
	if err != nil {
		return nil, err
	}

	byLower := make(map[string]label, len(raw))
	for _, l := range raw {
		parsed, err := parseLabel(l)
		if err != nil {
			return nil, fmt.Errorf("github GET /repos/%s/labels: %w", c.repo, err)
		}
		lower := strings.ToLower(string(parsed.name))
		if existing, dup := byLower[lower]; dup {
			return nil, fmt.Errorf("github GET /repos/%s/labels: duplicate live labels %q and %q", c.repo, existing.name, parsed.name)
		}
		byLower[lower] = parsed
	}
	return byLower, nil
}

// diffLabel compares a live GitHub label against desired settings and returns
// the update Change when any managed attribute differs. When wantDesc is nil,
// the label's description is left unmanaged.
func diffLabel(live label, wantName, wantColor string, wantDesc *config.LabelDescription) (Change, bool) {
	descMatches := wantDesc == nil || live.description == string(*wantDesc)
	if string(live.name) == wantName && string(live.color) == wantColor && descMatches {
		return Change{}, false
	}
	targetDesc := live.description
	if wantDesc != nil {
		targetDesc = string(*wantDesc)
	}
	return Change{
		Resource: "label",
		Name:     fmt.Sprintf("%q", wantName),
		Kind:     ChangeUpdate,
		Summary:  fmt.Sprintf("%q (#%s %q) -> %q (#%s %q)", live.name, live.color, live.description, wantName, wantColor, targetDesc),
	}, true
}

func (c *Client) planLabels(ctx context.Context, desired config.LabelsConfig) ([]Change, []labelOp, error) {
	liveByLower, err := c.fetchLabels(ctx)
	if err != nil {
		return nil, nil, err
	}

	desiredNames := slices.Sorted(maps.Keys(desired))
	matchedLive := make(map[string]bool, len(desiredNames))

	var changes []Change
	var ops []labelOp

	// 1. Creates and in-place updates.
	for _, name := range desiredNames {
		lc := desired[name]
		lower := strings.ToLower(name)
		live, exists := liveByLower[lower]
		if !exists {
			var createDesc config.LabelDescription
			if lc.Description != nil {
				createDesc = *lc.Description
			}
			changes = append(changes, Change{
				Resource: "label",
				Name:     fmt.Sprintf("%q", name),
				Kind:     ChangeCreate,
				Summary:  fmt.Sprintf("#%s %q", lc.Color, createDesc),
			})
			ops = append(ops, labelOp{
				kind:        ChangeCreate,
				name:        name,
				color:       string(lc.Color),
				description: &createDesc,
			})
			continue
		}

		matchedLive[lower] = true
		if ch, changed := diffLabel(live, name, string(lc.Color), lc.Description); changed {
			changes = append(changes, ch)
			ops = append(ops, labelOp{
				kind:        ChangeUpdate,
				currentName: string(live.name),
				name:        name,
				color:       string(lc.Color),
				description: lc.Description,
			})
		}
	}

	// 2. Prune unlisted live labels in deterministic order.
	var toDelete []string
	for lower, live := range liveByLower {
		if !matchedLive[lower] {
			toDelete = append(toDelete, string(live.name))
		}
	}
	slices.Sort(toDelete)
	for _, name := range toDelete {
		changes = append(changes, Change{
			Resource: "label",
			Name:     fmt.Sprintf("%q", name),
			Kind:     ChangeDelete,
			Summary:  "delete",
		})
		ops = append(ops, labelOp{
			kind:        ChangeDelete,
			currentName: name,
		})
	}

	return changes, ops, nil
}

func (c *Client) createLabel(ctx context.Context, payload labelCreatePayload) (labelResponse, error) {
	return requestJSON[labelResponse](ctx, c, http.MethodPost, "/repos/"+c.repo.String()+"/labels", nil, payload)
}

func (c *Client) updateLabel(ctx context.Context, currentName string, payload labelUpdatePayload) (labelResponse, error) {
	path := "/repos/" + c.repo.String() + "/labels/" + url.PathEscape(currentName)
	return requestJSON[labelResponse](ctx, c, http.MethodPatch, path, nil, payload)
}

func (c *Client) deleteLabel(ctx context.Context, name string) error {
	path := "/repos/" + c.repo.String() + "/labels/" + url.PathEscape(name)
	body, err := c.makeRequest(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return err
	}
	if len(body) != 0 {
		return fmt.Errorf("github DELETE %s: expected empty response body", path)
	}
	return nil
}

func (c *Client) applyLabels(ctx context.Context, ops []labelOp) error {
	base := "/repos/" + c.repo.String() + "/labels"
	for _, op := range ops {
		switch op.kind {
		case ChangeCreate:
			var desc string
			if op.description != nil {
				desc = string(*op.description)
			}
			got, err := c.createLabel(ctx, labelCreatePayload{
				Name:        op.name,
				Color:       op.color,
				Description: desc,
			})
			if err != nil {
				return err
			}
			if err := verifyLabelResponse(http.MethodPost, base, op, got); err != nil {
				return err
			}
		case ChangeUpdate:
			payload := labelUpdatePayload{
				Color:       op.color,
				Description: op.description,
			}
			if op.currentName != op.name {
				payload.NewName = op.name
			}
			got, err := c.updateLabel(ctx, op.currentName, payload)
			if err != nil {
				return err
			}
			path := base + "/" + url.PathEscape(op.currentName)
			if err := verifyLabelResponse(http.MethodPatch, path, op, got); err != nil {
				return err
			}
		case ChangeDelete:
			if err := c.deleteLabel(ctx, op.currentName); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) exportLabels(ctx context.Context) (*config.LabelsConfig, error) {
	liveByLower, err := c.fetchLabels(ctx)
	if err != nil {
		return nil, err
	}

	keys := slices.Sorted(maps.Keys(liveByLower))
	out := make(config.LabelsConfig, len(liveByLower))
	for _, k := range keys {
		l := liveByLower[k]
		desc, err := config.ParseLabelDescription(l.description)
		if err != nil {
			return nil, fmt.Errorf("export %s: labels.%q.description: %w", c.repo, l.name, err)
		}
		lc := config.LabelConfig{Color: l.color}
		if desc != "" {
			lc.Description = &desc
		}
		out[string(l.name)] = lc
	}
	return &out, nil
}

func verifyLabelResponse(method, path string, op labelOp, got labelResponse) error {
	actual, err := parseLabel(got)
	if err != nil {
		return fmt.Errorf("github %s %s: %w", method, path, err)
	}
	if ch, changed := diffLabel(actual, op.name, op.color, op.description); changed {
		return fmt.Errorf("github %s %s: applied label still differs: %s", method, path, ch)
	}
	return nil
}
