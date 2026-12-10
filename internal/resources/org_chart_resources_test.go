package resources

import (
	"context"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

func schemaOf(t *testing.T, r resource.Resource) schema.Schema {
	t.Helper()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.Schema
}

func typeName(r resource.Resource) string {
	resp := &resource.MetadataResponse{}
	r.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "shoehorn"}, resp)
	return resp.TypeName
}

func TestTeamPlacementResource_Schema(t *testing.T) {
	r := NewTeamPlacementResource()
	if got := typeName(r); got != "shoehorn_team_placement" {
		t.Fatalf("TypeName = %q", got)
	}
	attrs := schemaOf(t, r).Attributes
	if !attrs["team_id"].IsRequired() || !attrs["department_id"].IsOptional() || !attrs["parent_team_id"].IsOptional() || !attrs["id"].IsComputed() {
		t.Fatalf("attributes = %+v", attrs)
	}
	// A team sits under a department or a team, not both: the plan must refuse both.
	for _, name := range []string{"department_id", "parent_team_id"} {
		if len(attrs[name].(schema.StringAttribute).Validators) == 0 {
			t.Errorf("%s has no validator; both at once must be refused at plan time", name)
		}
	}
	if len(attrs["team_id"].(schema.StringAttribute).PlanModifiers) == 0 {
		t.Error("changing team_id must replace the placement")
	}
}

func TestTeamPlacementModel_RoundTrip(t *testing.T) {
	cases := []struct {
		name  string
		model TeamPlacementResourceModel
		want  client.TeamPlacement
	}{
		{"in a department", TeamPlacementResourceModel{TeamID: types.StringValue("t-1"), DepartmentID: types.StringValue("d-1"), ParentTeamID: types.StringNull()},
			client.TeamPlacement{TeamID: "t-1", DepartmentID: strPtr("d-1")}},
		{"under a team", TeamPlacementResourceModel{TeamID: types.StringValue("t-2"), DepartmentID: types.StringNull(), ParentTeamID: types.StringValue("t-1")},
			client.TeamPlacement{TeamID: "t-2", ParentTeamID: strPtr("t-1")}},
		{"top level", TeamPlacementResourceModel{TeamID: types.StringValue("t-3"), DepartmentID: types.StringNull(), ParentTeamID: types.StringNull()},
			client.TeamPlacement{TeamID: "t-3"}},
	}
	for _, tc := range cases {
		got := tc.model.placement()
		if got.TeamID != tc.want.TeamID || !sameStr(got.DepartmentID, tc.want.DepartmentID) || !sameStr(got.ParentTeamID, tc.want.ParentTeamID) {
			t.Errorf("%s: placement = %+v, want %+v", tc.name, got, tc.want)
		}
		var back TeamPlacementResourceModel
		back.fill(&got)
		if back.ID.ValueString() != tc.want.TeamID || back.TeamID.ValueString() != tc.want.TeamID ||
			back.DepartmentID.ValueString() != deref(tc.want.DepartmentID) || back.DepartmentID.IsNull() != (tc.want.DepartmentID == nil) ||
			back.ParentTeamID.ValueString() != deref(tc.want.ParentTeamID) || back.ParentTeamID.IsNull() != (tc.want.ParentTeamID == nil) {
			t.Errorf("%s: read back = %+v", tc.name, back)
		}
	}
}

func TestOrganizationResource_Schema(t *testing.T) {
	r := NewOrganizationResource()
	if got := typeName(r); got != "shoehorn_organization" {
		t.Fatalf("TypeName = %q", got)
	}
	attrs := schemaOf(t, r).Attributes
	if !attrs["name"].IsRequired() || !attrs["id"].IsComputed() {
		t.Fatalf("attributes = %+v", attrs)
	}
	if len(attrs["name"].(schema.StringAttribute).Validators) == 0 {
		t.Error("name has no length validator (Shoehorn takes 1 to 80 characters)")
	}
}

func TestOrganizationModel_Fill(t *testing.T) {
	var m OrganizationResourceModel
	if kept := m.fill(&client.Organization{Name: "Acme", Source: "profile"}); !kept || m.Name.ValueString() != "Acme" || m.ID.ValueString() != organizationID {
		t.Fatalf("saved name: kept=%v model=%+v", kept, m)
	}
	// The name was cleared outside Terraform and Shoehorn shows the licensee: not ours any more.
	if kept := m.fill(&client.Organization{Name: "Licensee AB", Source: "license"}); kept {
		t.Fatal("a licensee fallback must leave state so Terraform sets the name again")
	}
}

func TestOrgChartResources_Configure(t *testing.T) {
	c := client.NewClient("https://test.example.com", "key", 30*time.Second)
	placement, org := &TeamPlacementResource{}, &OrganizationResource{}
	for _, tc := range []struct {
		r   resource.ResourceWithConfigure
		got func() *client.Client
	}{{placement, func() *client.Client { return placement.client }}, {org, func() *client.Client { return org.client }}} {
		r := tc.r
		resp := &resource.ConfigureResponse{}
		r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: c}, resp)
		if resp.Diagnostics.HasError() || tc.got() != c {
			t.Fatalf("%T: client not set: %v", r, resp.Diagnostics)
		}
		resp = &resource.ConfigureResponse{}
		r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: "not a client"}, resp)
		if !resp.Diagnostics.HasError() {
			t.Fatalf("%T: wrong provider data must be an error", r)
		}
	}
}

func strPtr(s string) *string { return &s }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func sameStr(a, b *string) bool { return deref(a) == deref(b) && (a == nil) == (b == nil) }
