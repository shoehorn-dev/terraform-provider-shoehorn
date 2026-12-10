package client

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"
)

// chartServer answers the org chart GET with the given body and records each PUT body.
func chartServer(t *testing.T, chart map[string]any) (*Client, *[]map[string]any) {
	t.Helper()
	var puts []map[string]any
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/organization/org-chart":
			_ = json.NewEncoder(w).Encode(chart)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/admin/org-chart":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("PUT body is not JSON: %s", raw)
			}
			puts = append(puts, body)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	return setupClientWithServer(server), &puts
}

func TestGetTeamPlacement(t *testing.T) {
	c, _ := chartServer(t, map[string]any{"teams": []map[string]any{
		{"id": "t-1", "department_id": "d-1", "parent_team_id": nil},
		{"id": "t-2", "department_id": nil, "parent_team_id": "t-1"},
		{"id": "t-3", "department_id": nil, "parent_team_id": nil},
	}})
	for id, want := range map[string]TeamPlacement{
		"t-1": {TeamID: "t-1", DepartmentID: strPtr("d-1")},
		"t-2": {TeamID: "t-2", ParentTeamID: strPtr("t-1")},
		"t-3": {TeamID: "t-3"},
	} {
		got, err := c.GetTeamPlacement(testCtx(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*got, want) {
			t.Errorf("%s: got %+v, want %+v", id, *got, want)
		}
	}
	if _, err := c.GetTeamPlacement(testCtx(), "gone"); !IsNotFound(err) {
		t.Fatalf("a team that isn't there must be not found, got %v", err)
	}
}

// Both fields go every time: a placement that moves from a department to a parent team must
// clear the department, and the top level clears both.
func TestSetTeamPlacement_SendsBothFields(t *testing.T) {
	c, puts := chartServer(t, map[string]any{})
	for _, p := range []TeamPlacement{
		{TeamID: "t-1", DepartmentID: strPtr("d-1")},
		{TeamID: "t-2", ParentTeamID: strPtr("t-1")},
		{TeamID: "t-3"},
	} {
		if err := c.SetTeamPlacement(testCtx(), p); err != nil {
			t.Fatal(err)
		}
	}
	want := []map[string]any{
		{"teams": []any{map[string]any{"team_id": "t-1", "department_id": "d-1", "parent_team_id": nil}}},
		{"teams": []any{map[string]any{"team_id": "t-2", "department_id": nil, "parent_team_id": "t-1"}}},
		{"teams": []any{map[string]any{"team_id": "t-3", "department_id": nil, "parent_team_id": nil}}},
	}
	if !reflect.DeepEqual(*puts, want) {
		t.Fatalf("PUT bodies = %v\nwant %v", *puts, want)
	}
}

func TestGetOrganization(t *testing.T) {
	c, _ := chartServer(t, map[string]any{"organization": map[string]any{"name": "Acme", "source": "profile"}})
	org, err := c.GetOrganization(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if org.Name != "Acme" || org.Source != "profile" || !org.Saved() {
		t.Fatalf("organization = %+v", org)
	}
	c, _ = chartServer(t, map[string]any{"organization": map[string]any{"name": "Licensee AB", "source": "license"}})
	if org, err := c.GetOrganization(testCtx()); err != nil || org.Saved() {
		t.Fatalf("a licensee fallback is not a saved name: %+v %v", org, err)
	}
}

func TestSetOrganizationName(t *testing.T) {
	c, puts := chartServer(t, map[string]any{})
	if err := c.SetOrganizationName(testCtx(), "Acme"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetOrganizationName(testCtx(), ""); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{"organization_name": "Acme"}, {"organization_name": ""}}
	if !reflect.DeepEqual(*puts, want) {
		t.Fatalf("PUT bodies = %v, want %v", *puts, want)
	}
}

func strPtr(s string) *string { return &s }
