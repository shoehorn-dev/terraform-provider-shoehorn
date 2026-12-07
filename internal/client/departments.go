package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Departments live in the org chart: read with its GET, changed through its batch save (Shoehorn 0.7.1 or later).
const (
	orgChartReadPath  = "/api/v1/organization/org-chart"
	orgChartWritePath = "/api/v1/admin/org-chart"
	// departmentClientID labels the department a create adds; the save answers with its id under this label.
	departmentClientID = "terraform"
)

// Department is an org chart department.
type Department struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	ParentDepartmentID *string  `json:"parent_department_id"`
	ManagerUserIDs     []string `json:"manager_user_ids"`
}

// DepartmentInput is what a create or update sets; a nil parent is the top level.
type DepartmentInput struct {
	Name               string
	Description        string
	ParentDepartmentID *string
	ManagerUserIDs     []string
}

func (in DepartmentInput) managers() []string {
	if in.ManagerUserIDs == nil {
		return []string{}
	}
	return in.ManagerUserIDs
}

// GetDepartment reads one department; a department that isn't there is ErrNotFound.
func (c *Client) GetDepartment(ctx context.Context, id string) (*Department, error) {
	body, err := c.Get(ctx, orgChartReadPath)
	if err != nil {
		return nil, fmt.Errorf("get org chart: %w", err)
	}
	var chart struct {
		Departments []Department `json:"departments"`
	}
	if err := json.Unmarshal(body, &chart); err != nil {
		return nil, fmt.Errorf("unmarshal org chart: %w", err)
	}
	for _, d := range chart.Departments {
		if d.ID == id {
			if d.ManagerUserIDs == nil {
				d.ManagerUserIDs = []string{}
			}
			return &d, nil
		}
	}
	return nil, fmt.Errorf("department %s: %w", id, ErrNotFound)
}

// CreateDepartment adds a department and returns its id.
func (c *Client) CreateDepartment(ctx context.Context, in DepartmentInput) (string, error) {
	body, err := c.Put(ctx, orgChartWritePath, map[string]any{
		"departments": map[string]any{"create": []map[string]any{{
			"client_id":            departmentClientID,
			"name":                 in.Name,
			"description":          in.Description,
			"parent_department_id": in.ParentDepartmentID,
			"manager_user_ids":     in.managers(),
		}}},
	})
	if err != nil {
		return "", fmt.Errorf("create department %q: %w", in.Name, err)
	}
	var resp struct {
		Created map[string]string `json:"created"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("unmarshal create department response: %w", err)
	}
	id := resp.Created[departmentClientID]
	if id == "" {
		return "", fmt.Errorf("create department %q: Shoehorn didn't return its id", in.Name)
	}
	return id, nil
}

// UpdateDepartment sets every field, so a removed parent or manager is removed in Shoehorn too.
func (c *Client) UpdateDepartment(ctx context.Context, id string, in DepartmentInput) error {
	_, err := c.Put(ctx, orgChartWritePath, map[string]any{
		"departments": map[string]any{"update": []map[string]any{{
			"id":                   id,
			"name":                 in.Name,
			"description":          in.Description,
			"parent_department_id": in.ParentDepartmentID,
			"manager_user_ids":     in.managers(),
		}}},
	})
	if err != nil {
		return fmt.Errorf("update department %s: %w", id, err)
	}
	return nil
}

// DeleteDepartment removes a department; what was inside it moves up one level. A department already gone is not an error.
func (c *Client) DeleteDepartment(ctx context.Context, id string) error {
	_, err := c.Put(ctx, orgChartWritePath, map[string]any{
		"departments": map[string]any{"delete": []string{id}},
	})
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == "UNKNOWN_DEPARTMENT" {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete department %s: %w", id, err)
	}
	return nil
}
