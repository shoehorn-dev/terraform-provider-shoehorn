package resources

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

// An update replaces the whole policy on the server, so what Terraform does
// not manage has to be sent back as it was.
func TestKeepUnmanagedPolicyFields(t *testing.T) {
	current := &client.ForgeApprovalPolicy{
		Priority:         7,
		AutoApproveAfter: 3600,
		Conditions: &client.ApprovalConditions{
			Actions:              []string{"old"},
			RequireForProduction: true,
			MetadataMatches:      json.RawMessage(`{"env":"prod"}`),
		},
	}
	req := client.UpdateApprovalPolicyRequest{Conditions: &client.ApprovalConditions{Actions: []string{"new"}}}

	keepUnmanagedPolicyFields(current, &req)

	if req.Priority == nil || *req.Priority != 7 {
		t.Errorf("Priority = %v, want 7", req.Priority)
	}
	if req.AutoApproveAfter == nil || *req.AutoApproveAfter != 3600 {
		t.Errorf("AutoApproveAfter = %v, want 3600", req.AutoApproveAfter)
	}
	if !req.Conditions.RequireForProduction || string(req.Conditions.MetadataMatches) != `{"env":"prod"}` {
		t.Errorf("Conditions = %+v", req.Conditions)
	}
	if len(req.Conditions.Actions) != 1 || req.Conditions.Actions[0] != "new" {
		t.Errorf("Actions = %v, want the planned ones", req.Conditions.Actions)
	}
}

func TestKeepUnmanagedPolicyFields_NoConditionsOnTheServer(t *testing.T) {
	req := client.UpdateApprovalPolicyRequest{Conditions: &client.ApprovalConditions{Actions: []string{"new"}}}
	keepUnmanagedPolicyFields(&client.ForgeApprovalPolicy{}, &req)
	if req.Conditions.RequireForProduction || req.Conditions.MetadataMatches != nil {
		t.Errorf("Conditions = %+v", req.Conditions)
	}
}

// An empty list would be null after apply, which Terraform reports as an
// inconsistent result once the policy already exists.
func TestForgeApprovalPolicyResource_Schema_ConditionListsRefuseEmpty(t *testing.T) {
	r := NewForgeApprovalPolicyResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	for _, name := range []string{"actions", "mold_slugs"} {
		t.Run(name, func(t *testing.T) {
			attr, ok := resp.Schema.Attributes[name].(schema.ListAttribute)
			if !ok {
				t.Fatalf("%s is not a list attribute", name)
			}
			empty := types.ListValueMust(types.StringType, nil)
			refused := false
			for _, v := range attr.Validators {
				vr := &validator.ListResponse{}
				v.ValidateList(context.Background(), validator.ListRequest{ConfigValue: empty}, vr)
				refused = refused || vr.Diagnostics.HasError()
			}
			if !refused {
				t.Errorf("an empty %s list passes validation", name)
			}
		})
	}
}
