package client

import (
	"context"
	"encoding/json"
	"fmt"
)

// TeamPlacement is where a team sits in the org chart: in a department, under another team, or
// (both nil) at the top level. Shoehorn refuses both at once.
type TeamPlacement struct {
	TeamID       string
	DepartmentID *string
	ParentTeamID *string
}

// Organization is the name at the top of the org chart. Source is "profile" for a saved name,
// "license" when Shoehorn falls back to the licensee, "none" when there is neither.
type Organization struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// Saved reports whether the name is one someone set, rather than the fallback.
func (o Organization) Saved() bool { return o.Source == "profile" }

type orgChartTeam struct {
	ID           string  `json:"id"`
	DepartmentID *string `json:"department_id"`
	ParentTeamID *string `json:"parent_team_id"`
}

// GetTeamPlacement reads where one team sits; a team that isn't there is ErrNotFound.
func (c *Client) GetTeamPlacement(ctx context.Context, teamID string) (*TeamPlacement, error) {
	body, err := c.Get(ctx, orgChartReadPath)
	if err != nil {
		return nil, fmt.Errorf("get org chart: %w", err)
	}
	var chart struct {
		Teams []orgChartTeam `json:"teams"`
	}
	if err := json.Unmarshal(body, &chart); err != nil {
		return nil, fmt.Errorf("unmarshal org chart: %w", err)
	}
	for _, t := range chart.Teams {
		if t.ID == teamID {
			return &TeamPlacement{TeamID: t.ID, DepartmentID: nonEmpty(t.DepartmentID), ParentTeamID: nonEmpty(t.ParentTeamID)}, nil
		}
	}
	return nil, fmt.Errorf("team %s: %w", teamID, ErrNotFound)
}

// SetTeamPlacement puts a team where p says. Both fields are sent, so moving a team clears where it was.
func (c *Client) SetTeamPlacement(ctx context.Context, p TeamPlacement) error {
	_, err := c.Put(ctx, orgChartWritePath, map[string]any{
		"teams": []map[string]any{{
			"team_id":        p.TeamID,
			"department_id":  p.DepartmentID,
			"parent_team_id": p.ParentTeamID,
		}},
	})
	if err != nil {
		return fmt.Errorf("place team %s: %w", p.TeamID, err)
	}
	return nil
}

// GetOrganization reads the name at the top of the org chart.
func (c *Client) GetOrganization(ctx context.Context) (*Organization, error) {
	body, err := c.Get(ctx, orgChartReadPath)
	if err != nil {
		return nil, fmt.Errorf("get org chart: %w", err)
	}
	var chart struct {
		Organization Organization `json:"organization"`
	}
	if err := json.Unmarshal(body, &chart); err != nil {
		return nil, fmt.Errorf("unmarshal org chart: %w", err)
	}
	return &chart.Organization, nil
}

// SetOrganizationName saves the name at the top of the org chart; "" clears it.
func (c *Client) SetOrganizationName(ctx context.Context, name string) error {
	if _, err := c.Put(ctx, orgChartWritePath, map[string]any{"organization_name": name}); err != nil {
		return fmt.Errorf("set organization name: %w", err)
	}
	return nil
}

func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}
