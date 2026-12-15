package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// GitOpsResource represents a GitOps resource (Application, Kustomization, HelmRelease, etc.)
// pushed by a K8s agent. These are read-only in the API.
type GitOpsResource struct {
	ID             string `json:"id"`
	ClusterID      string `json:"cluster_id"`
	Tool           string `json:"tool"`
	Namespace      string `json:"namespace"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	SyncStatus     string `json:"sync_status"`
	HealthStatus   string `json:"health_status"`
	SourceURL      string `json:"source_url,omitempty"`
	SourcePath     string `json:"source_path,omitempty"`
	Revision       string `json:"revision,omitempty"`
	TargetRevision string `json:"target_revision,omitempty"`
	AutoSync       bool   `json:"auto_sync"`
	Suspended      bool   `json:"suspended"`
	ChartName      string `json:"chart_name,omitempty"`
	ChartVersion   string `json:"chart_version,omitempty"`
	EntityID       string `json:"entity_id,omitempty"`
	EntityName     string `json:"entity_name,omitempty"`
	OwnerTeam      string `json:"owner_team,omitempty"`
	LastSyncedAt   string `json:"last_synced_at,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

// GitOpsStats represents aggregate statistics for GitOps resources.
type GitOpsStats struct {
	Total     int `json:"total"`
	Synced    int `json:"synced"`
	OutOfSync int `json:"out_of_sync"`
	Failed    int `json:"failed"`
	Suspended int `json:"suspended"`
	Unknown   int `json:"unknown"`
}

// ListGitOpsResourcesParams contains optional filter parameters for listing GitOps resources.
type ListGitOpsResourcesParams struct {
	ClusterID    string
	Tool         string
	SyncStatus   string
	HealthStatus string
}

// gitOpsListResponse wraps one page of /api/v1/operations/gitops. The API
// pages by cursor and sends no total.
type gitOpsListResponse struct {
	Resources  []GitOpsResource `json:"resources"`
	NextCursor string           `json:"next_cursor"`
}

// List calls read every page. listPageSize is the rows asked for per request
// (the platform's lists take up to 200), and maxListPages stops a server that
// never ends its pages.
const (
	listPageSize = 100
	maxListPages = 200
)

// gitOpsResourceResponse wraps a single resource response.
type gitOpsResourceResponse struct {
	Resource GitOpsResource `json:"resource"`
}

// ListGitOpsResources retrieves every GitOps resource matching the filters,
// reading all pages. The count returned is the number of resources: the API
// sends no total of its own.
func (c *Client) ListGitOpsResources(ctx context.Context, params ListGitOpsResourcesParams) ([]GitOpsResource, int, error) {
	q := url.Values{}
	if params.ClusterID != "" {
		q.Set("cluster_id", params.ClusterID)
	}
	if params.Tool != "" {
		q.Set("tool", params.Tool)
	}
	if params.SyncStatus != "" {
		q.Set("sync_status", params.SyncStatus)
	}
	if params.HealthStatus != "" {
		q.Set("health_status", params.HealthStatus)
	}
	q.Set("limit", strconv.Itoa(listPageSize))

	var all []GitOpsResource
	for page := 0; page < maxListPages; page++ {
		body, err := c.Get(ctx, "/api/v1/operations/gitops?"+q.Encode())
		if err != nil {
			return nil, 0, fmt.Errorf("list gitops resources: %w", err)
		}
		var resp gitOpsListResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, 0, fmt.Errorf("unmarshal gitops resources response: %w", err)
		}
		all = append(all, resp.Resources...)
		if resp.NextCursor == "" || len(resp.Resources) == 0 {
			break
		}
		q.Set("cursor", resp.NextCursor)
	}
	return all, len(all), nil
}

// GetGitOpsResource retrieves a single GitOps resource by ID.
func (c *Client) GetGitOpsResource(ctx context.Context, id string) (*GitOpsResource, error) {
	body, err := c.Get(ctx, fmt.Sprintf("/api/v1/operations/gitops/%s", url.PathEscape(id)))
	if err != nil {
		return nil, fmt.Errorf("get gitops resource %s: %w", id, err)
	}

	// Try wrapped response first ({"resource": {...}})
	var wrapped gitOpsResourceResponse
	if err := json.Unmarshal(body, &wrapped); err != nil {
		return nil, fmt.Errorf("unmarshal gitops resource response: %w", err)
	}

	// If wrapped response had data, return it
	if wrapped.Resource.ID != "" {
		return &wrapped.Resource, nil
	}

	// Otherwise try direct response (resource at top level)
	var resource GitOpsResource
	if err := json.Unmarshal(body, &resource); err != nil {
		return nil, fmt.Errorf("unmarshal gitops resource response: %w", err)
	}

	return &resource, nil
}

// GetGitOpsStats retrieves aggregate GitOps statistics.
func (c *Client) GetGitOpsStats(ctx context.Context) (*GitOpsStats, error) {
	body, err := c.Get(ctx, "/api/v1/operations/gitops/stats")
	if err != nil {
		return nil, fmt.Errorf("get gitops stats: %w", err)
	}

	var stats GitOpsStats
	if err := json.Unmarshal(body, &stats); err != nil {
		return nil, fmt.Errorf("unmarshal gitops stats response: %w", err)
	}

	return &stats, nil
}
