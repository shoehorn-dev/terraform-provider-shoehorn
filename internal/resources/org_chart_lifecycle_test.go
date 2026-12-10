package resources

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

// chartStub answers the org chart GET with chart (or getStatus), answers each PUT with
// putStatus/putBody, and records the PUT bodies.
type chartStub struct {
	chart     map[string]any
	getStatus int
	putStatus int
	putBody   any
	puts      []map[string]any
}

func (s *chartStub) client(t *testing.T) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/organization/org-chart":
			if s.getStatus != 0 {
				w.WriteHeader(s.getStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(s.chart)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/admin/org-chart":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			s.puts = append(s.puts, body)
			if s.putStatus != 0 {
				w.WriteHeader(s.putStatus)
			}
			_ = json.NewEncoder(w).Encode(s.putBody)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	t.Cleanup(srv.Close)
	return client.NewClient(srv.URL, "key", 5*time.Second)
}

func stateOf(t *testing.T, r resource.Resource, model any) tfsdk.State {
	t.Helper()
	s := schemaOf(t, r)
	st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}
	if diags := st.Set(context.Background(), model); diags.HasError() {
		t.Fatal(diags)
	}
	return st
}

func readInto(t *testing.T, r resource.Resource, st tfsdk.State) (*resource.ReadResponse, bool) {
	t.Helper()
	resp := &resource.ReadResponse{State: st}
	r.Read(context.Background(), resource.ReadRequest{State: st}, resp)
	return resp, resp.State.Raw.IsNull()
}

func placed(team string) TeamPlacementResourceModel {
	return TeamPlacementResourceModel{ID: types.StringValue(team), TeamID: types.StringValue(team), DepartmentID: types.StringValue("d-old"), ParentTeamID: types.StringNull()}
}

func TestTeamPlacement_ReadFollowsShoehorn(t *testing.T) {
	stub := &chartStub{chart: map[string]any{"teams": []map[string]any{{"id": "t-2", "department_id": nil, "parent_team_id": "t-1"}}}}
	r := &TeamPlacementResource{client: stub.client(t)}
	resp, removed := readInto(t, r, stateOf(t, r, placed("t-2")))
	if resp.Diagnostics.HasError() || removed {
		t.Fatalf("diags %v removed %v", resp.Diagnostics, removed)
	}
	var got TeamPlacementResourceModel
	resp.State.Get(context.Background(), &got)
	if !got.DepartmentID.IsNull() || got.ParentTeamID.ValueString() != "t-1" {
		t.Fatalf("a sub-team moved in Shoehorn reads back as %+v", got)
	}
}

func TestTeamPlacement_ReadRemovesAGoneTeam(t *testing.T) {
	stub := &chartStub{chart: map[string]any{"teams": []map[string]any{}}}
	r := &TeamPlacementResource{client: stub.client(t)}
	if resp, removed := readInto(t, r, stateOf(t, r, placed("t-1"))); resp.Diagnostics.HasError() || !removed {
		t.Fatalf("a team that's gone must leave state: diags %v removed %v", resp.Diagnostics, removed)
	}
}

// A Shoehorn without the org chart endpoint answers 404: that is an error, not a reason to
// forget every placement and plan to create them again.
func TestTeamPlacement_ReadKeepsStateWhenTheEndpointIsMissing(t *testing.T) {
	stub := &chartStub{getStatus: http.StatusNotFound}
	r := &TeamPlacementResource{client: stub.client(t)}
	if resp, removed := readInto(t, r, stateOf(t, r, placed("t-1"))); !resp.Diagnostics.HasError() || removed {
		t.Fatalf("want an error and state kept: diags %v removed %v", resp.Diagnostics, removed)
	}
}

func TestTeamPlacement_DeleteMovesToTheTopAndIgnoresAGoneTeam(t *testing.T) {
	stub := &chartStub{}
	r := &TeamPlacementResource{client: stub.client(t)}
	resp := &resource.DeleteResponse{}
	r.Delete(context.Background(), resource.DeleteRequest{State: stateOf(t, r, placed("t-1"))}, resp)
	if resp.Diagnostics.HasError() || len(stub.puts) != 1 {
		t.Fatalf("diags %v puts %v", resp.Diagnostics, stub.puts)
	}
	team := stub.puts[0]["teams"].([]any)[0].(map[string]any)
	if team["team_id"] != "t-1" || team["department_id"] != nil || team["parent_team_id"] != nil {
		t.Fatalf("delete sent %v, want the top level", team)
	}

	gone := &chartStub{putStatus: http.StatusBadRequest, putBody: map[string]any{"error": map[string]any{"code": "UNKNOWN_TEAM", "message": "team t-1 does not exist"}}}
	r = &TeamPlacementResource{client: gone.client(t)}
	resp = &resource.DeleteResponse{}
	r.Delete(context.Background(), resource.DeleteRequest{State: stateOf(t, r, placed("t-1"))}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("removing the placement of a team that's gone must not fail: %v", resp.Diagnostics)
	}
}

func TestOrganization_ReadLeavesStateWhenTheNameWasCleared(t *testing.T) {
	stub := &chartStub{chart: map[string]any{"organization": map[string]any{"name": "Licensee AB", "source": "license"}}}
	r := &OrganizationResource{client: stub.client(t)}
	st := stateOf(t, r, OrganizationResourceModel{ID: types.StringValue(organizationID), Name: types.StringValue("Acme")})
	if resp, removed := readInto(t, r, st); resp.Diagnostics.HasError() || !removed {
		t.Fatalf("diags %v removed %v", resp.Diagnostics, removed)
	}
}

func TestOrganization_DeleteClearsTheName(t *testing.T) {
	stub := &chartStub{}
	r := &OrganizationResource{client: stub.client(t)}
	resp := &resource.DeleteResponse{}
	r.Delete(context.Background(), resource.DeleteRequest{State: stateOf(t, r, OrganizationResourceModel{ID: types.StringValue(organizationID), Name: types.StringValue("Acme")})}, resp)
	if resp.Diagnostics.HasError() || len(stub.puts) != 1 || stub.puts[0]["organization_name"] != "" {
		t.Fatalf("diags %v puts %v", resp.Diagnostics, stub.puts)
	}
}

// "" in config would plan as "" but read back as null: refuse it at plan time.
func TestEmptyStringsAreRefused(t *testing.T) {
	check := func(r resource.Resource, name string) {
		t.Helper()
		a := schemaOf(t, r).Attributes[name].(schema.StringAttribute)
		resp := &validator.StringResponse{}
		for _, v := range a.Validators {
			func() {
				// ConflictsWith reads the whole config, which this bare request doesn't carry.
				defer func() { _ = recover() }()
				v.ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue("")}, resp)
			}()
		}
		if !resp.Diagnostics.HasError() {
			t.Errorf("%s accepts an empty string", name)
		}
	}
	check(NewTeamPlacementResource(), "team_id")
	check(NewTeamPlacementResource(), "department_id")
	check(NewTeamPlacementResource(), "parent_team_id")
	check(NewOrganizationResource(), "name")
}
