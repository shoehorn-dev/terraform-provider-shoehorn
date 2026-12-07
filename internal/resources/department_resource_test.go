package resources

import (
	"context"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

func TestDepartmentResource_Metadata(t *testing.T) {
	resp := &resource.MetadataResponse{}
	NewDepartmentResource().Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "shoehorn"}, resp)
	if resp.TypeName != "shoehorn_department" {
		t.Errorf("TypeName = %q", resp.TypeName)
	}
}

func TestDepartmentResource_Schema(t *testing.T) {
	resp := &resource.SchemaResponse{}
	NewDepartmentResource().Schema(context.Background(), resource.SchemaRequest{}, resp)
	attrs := resp.Schema.Attributes
	for name, want := range map[string]string{
		"id": "computed", "name": "required", "description": "optional",
		"parent_department_id": "optional", "manager_user_ids": "optional",
	} {
		a, ok := attrs[name]
		if !ok {
			t.Errorf("schema missing %q", name)
			continue
		}
		got := map[bool]string{true: want}[(want == "required" && a.IsRequired()) || (want == "optional" && a.IsOptional()) || (want == "computed" && a.IsComputed())]
		if got == "" {
			t.Errorf("%s should be %s", name, want)
		}
	}
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
}

func TestDepartmentResource_Configure(t *testing.T) {
	r := &DepartmentResource{}
	c := client.NewClient("https://test.example.com", "key", 30*time.Second)
	resp := &resource.ConfigureResponse{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: c}, resp)
	if resp.Diagnostics.HasError() || r.client != c {
		t.Fatalf("client not set: %v", resp.Diagnostics)
	}
	resp = &resource.ConfigureResponse{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: "not a client"}, resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("wrong provider data must be an error")
	}
}

func TestDepartmentModel_RoundTrip(t *testing.T) {
	managers, diags := types.SetValue(types.StringType, []attr.Value{types.StringValue("u-2"), types.StringValue("u-1")})
	if diags.HasError() {
		t.Fatal(diags)
	}
	m := DepartmentResourceModel{
		Name: types.StringValue("Platform"), Description: types.StringValue("Runs the platform"),
		ParentDepartmentID: types.StringValue("d-1"), ManagerUserIDs: managers,
	}
	in, diags := m.input(context.Background())
	if diags.HasError() {
		t.Fatal(diags)
	}
	if in.Name != "Platform" || in.Description != "Runs the platform" || in.ParentDepartmentID == nil || *in.ParentDepartmentID != "d-1" || len(in.ManagerUserIDs) != 2 {
		t.Fatalf("input = %+v", in)
	}

	top := DepartmentResourceModel{Name: types.StringValue("Data"), Description: types.StringValue(""), ParentDepartmentID: types.StringNull(), ManagerUserIDs: types.SetNull(types.StringType)}
	in, diags = top.input(context.Background())
	if diags.HasError() || in.ParentDepartmentID != nil || len(in.ManagerUserIDs) != 0 {
		t.Fatalf("a department with no parent and no managers: %+v %v", in, diags)
	}

	var back DepartmentResourceModel
	diags = back.fill(context.Background(), &client.Department{ID: "d-9", Name: "Data", Description: "", ParentDepartmentID: nil, ManagerUserIDs: []string{}})
	if diags.HasError() || back.ID.ValueString() != "d-9" || !back.ParentDepartmentID.IsNull() || back.ManagerUserIDs.IsNull() || len(back.ManagerUserIDs.Elements()) != 0 {
		t.Fatalf("read back = %+v %v", back, diags)
	}
}
