package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

// orgChartServer answers the org chart GET with departments and records each PUT body.
func orgChartServer(t *testing.T, departments []map[string]any, putStatus int, putBody any) (*Client, *[]map[string]any) {
	t.Helper()
	var puts []map[string]any
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/organization/org-chart":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "v1", "departments": departments, "teams": []any{}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/admin/org-chart":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("PUT body is not JSON: %s", raw)
			}
			puts = append(puts, body)
			w.WriteHeader(putStatus)
			_ = json.NewEncoder(w).Encode(putBody)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	return setupClientWithServer(server), &puts
}

func TestGetDepartment(t *testing.T) {
	c, _ := orgChartServer(t, []map[string]any{
		{"id": "d-1", "name": "Engineering", "description": "Builds things", "parent_department_id": nil, "manager_user_ids": []string{"u-1"}},
		{"id": "d-2", "name": "Platform", "description": "", "parent_department_id": "d-1", "manager_user_ids": []string{}},
	}, http.StatusOK, nil)

	d, err := c.GetDepartment(testCtx(), "d-2")
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Platform" || d.ParentDepartmentID == nil || *d.ParentDepartmentID != "d-1" {
		t.Fatalf("department = %+v", d)
	}
	if _, err := c.GetDepartment(testCtx(), "gone"); !IsNotFound(err) {
		t.Fatalf("a department that isn't there must be not found, got %v", err)
	}
}

func TestCreateDepartment(t *testing.T) {
	c, puts := orgChartServer(t, nil, http.StatusOK, map[string]any{"success": true, "created": map[string]string{departmentClientID: "d-new"}})
	parent := "d-1"
	id, err := c.CreateDepartment(testCtx(), DepartmentInput{Name: "Platform", Description: "x", ParentDepartmentID: &parent, ManagerUserIDs: []string{"u-1"}})
	if err != nil || id != "d-new" {
		t.Fatalf("id %q, err %v", id, err)
	}
	create := (*puts)[0]["departments"].(map[string]any)["create"].([]any)[0].(map[string]any)
	if create["client_id"] != departmentClientID || create["name"] != "Platform" || create["parent_department_id"] != "d-1" {
		t.Fatalf("create = %v", create)
	}
	if managers := create["manager_user_ids"].([]any); len(managers) != 1 || managers[0] != "u-1" {
		t.Fatalf("managers = %v", managers)
	}
}

func TestCreateDepartment_NoIDInTheAnswer(t *testing.T) {
	c, _ := orgChartServer(t, nil, http.StatusOK, map[string]any{"success": true, "created": map[string]string{}})
	if _, err := c.CreateDepartment(testCtx(), DepartmentInput{Name: "Platform"}); err == nil {
		t.Fatal("an answer without the new id must be an error")
	}
}

// Every field is sent, so a cleared parent or an emptied manager list really clears.
func TestUpdateDepartment_SendsTheWholeDepartment(t *testing.T) {
	c, puts := orgChartServer(t, nil, http.StatusOK, map[string]any{"success": true, "created": map[string]string{}})
	if err := c.UpdateDepartment(testCtx(), "d-2", DepartmentInput{Name: "Platform", ManagerUserIDs: nil}); err != nil {
		t.Fatal(err)
	}
	update := (*puts)[0]["departments"].(map[string]any)["update"].([]any)[0].(map[string]any)
	parent, hasParent := update["parent_department_id"]
	if !hasParent || parent != nil {
		t.Fatalf("parent_department_id must be sent as null to move to the top level: %v", update)
	}
	if managers, ok := update["manager_user_ids"].([]any); !ok || len(managers) != 0 {
		t.Fatalf("manager_user_ids must be sent as an empty list: %v", update)
	}
	if update["id"] != "d-2" || update["name"] != "Platform" || update["description"] != "" {
		t.Fatalf("update = %v", update)
	}
}

func TestDeleteDepartment(t *testing.T) {
	c, puts := orgChartServer(t, nil, http.StatusOK, map[string]any{"success": true})
	if err := c.DeleteDepartment(testCtx(), "d-2"); err != nil {
		t.Fatal(err)
	}
	del := (*puts)[0]["departments"].(map[string]any)["delete"].([]any)
	if len(del) != 1 || del[0] != "d-2" {
		t.Fatalf("delete = %v", del)
	}
}

func TestDeleteDepartment_AlreadyGoneIsNotAnError(t *testing.T) {
	c, _ := orgChartServer(t, nil, http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "UNKNOWN_DEPARTMENT", "message": "department d-2 does not exist"}})
	if err := c.DeleteDepartment(testCtx(), "d-2"); err != nil {
		t.Fatalf("deleting a department that is already gone: %v", err)
	}
}

func TestSaveRefusalKeepsTheCode(t *testing.T) {
	c, _ := orgChartServer(t, nil, http.StatusConflict, map[string]any{"error": map[string]any{"code": "DUPLICATE_NAME", "message": "two departments would be called \"Platform\""}})
	_, err := c.CreateDepartment(testCtx(), DepartmentInput{Name: "Platform"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "DUPLICATE_NAME" {
		t.Fatalf("err = %v", err)
	}
}
