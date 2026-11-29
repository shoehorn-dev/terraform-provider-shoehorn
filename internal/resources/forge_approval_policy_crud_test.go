package resources

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

// What Shoehorn holds for the policy before Terraform touches it: fields the
// provider has no argument for, and timestamps as {seconds, nanos}.
const policyOnServer = `{"policy":{
	"id":"ap-1","name":"Old name","enabled":true,"priority":7,
	"conditions":{"actions":["old.action"],"require_for_production":true,"metadata_matches":{"env":"prod"}},
	"approval_chain":[{"name":"Lead","approvers":["lead@example.com"],"required_count":1}],
	"auto_approve_after":3600,
	"created_at":{"seconds":1748772000},"updated_at":{"seconds":1748772000}
}}`

type recordedCall struct {
	method string
	body   map[string]any
}

// policyServer answers GET with getStatus and getBody, and echoes writes back
// as the stored policy.
func policyServer(t *testing.T, getStatus int, getBody string) (*httptest.Server, *[]recordedCall) {
	t.Helper()
	calls := &[]recordedCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		call := recordedCall{method: r.Method}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &call.body); err != nil {
				t.Errorf("request body is not JSON: %v", err)
			}
		}
		*calls = append(*calls, call)

		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(getStatus)
			if _, err := io.WriteString(w, getBody); err != nil {
				t.Error(err)
			}
			return
		}
		if _, err := io.WriteString(w, policyOnServer); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

// plannedPolicy is a plan with one action, one mold and one step.
func plannedPolicy(t *testing.T, r resource.Resource) tfsdk.Plan {
	t.Helper()
	ctx := context.Background()
	model := &ForgeApprovalPolicyResourceModel{}
	diags := mapApprovalPolicyToState(ctx, &client.ForgeApprovalPolicy{
		ID: "ap-1", Name: "Production changes", Enabled: true,
		Conditions:    &client.ApprovalConditions{Actions: []string{"github.repo.create"}, MoldSlugs: []string{"create-github-repo"}},
		ApprovalChain: []client.ApprovalStep{{Name: "Lead", Approvers: []string{"lead@example.com"}, RequiredCount: 1}},
	}, model)
	if diags.HasError() {
		t.Fatalf("build model: %v", diags)
	}

	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)
	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	if diags := plan.Set(ctx, model); diags.HasError() {
		t.Fatalf("build plan: %v", diags)
	}
	return plan
}

func writesIn(calls []recordedCall) []recordedCall {
	var out []recordedCall
	for _, c := range calls {
		if c.method != http.MethodGet {
			out = append(out, c)
		}
	}
	return out
}

func TestForgeApprovalPolicyResource_Create_SendsBothConditionLists(t *testing.T) {
	srv, calls := policyServer(t, http.StatusOK, policyOnServer)
	r := &ForgeApprovalPolicyResource{client: client.NewClient(srv.URL, "key", 5*time.Second)}
	plan := plannedPolicy(t, r)

	resp := &resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", resp.Diagnostics)
	}

	writes := writesIn(*calls)
	if len(writes) != 1 || writes[0].method != http.MethodPost {
		t.Fatalf("writes = %+v, want one POST", writes)
	}
	conditions, ok := writes[0].body["conditions"].(map[string]any)
	if !ok {
		t.Fatalf("the create sent no conditions: %v", writes[0].body)
	}
	if got := conditions["actions"]; len(got.([]any)) != 1 || got.([]any)[0] != "github.repo.create" {
		t.Errorf("actions = %v", got)
	}
	slugs, ok := conditions["mold_slugs"].([]any)
	if !ok || len(slugs) != 1 || slugs[0] != "create-github-repo" {
		t.Errorf("mold_slugs = %v", conditions["mold_slugs"])
	}
}

// An update replaces the whole policy on the server. What Terraform has no
// argument for must go back as it was read.
func TestForgeApprovalPolicyResource_Update_SendsBackWhatItDoesNotManage(t *testing.T) {
	srv, calls := policyServer(t, http.StatusOK, policyOnServer)
	r := &ForgeApprovalPolicyResource{client: client.NewClient(srv.URL, "key", 5*time.Second)}
	plan := plannedPolicy(t, r)

	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}

	writes := writesIn(*calls)
	if len(writes) != 1 {
		t.Fatalf("writes = %+v, want one", writes)
	}
	body := writes[0].body
	if body["priority"] != float64(7) || body["auto_approve_after"] != float64(3600) {
		t.Errorf("priority = %v, auto_approve_after = %v, want 7 and 3600", body["priority"], body["auto_approve_after"])
	}
	conditions, ok := body["conditions"].(map[string]any)
	if !ok {
		t.Fatalf("the update sent no conditions: %v", body)
	}
	if conditions["require_for_production"] != true {
		t.Errorf("require_for_production = %v, want true", conditions["require_for_production"])
	}
	if matches, ok := conditions["metadata_matches"].(map[string]any); !ok || matches["env"] != "prod" {
		t.Errorf("metadata_matches = %v", conditions["metadata_matches"])
	}
	if got := conditions["actions"].([]any); len(got) != 1 || got[0] != "github.repo.create" {
		t.Errorf("actions = %v, want the planned ones", got)
	}
}

func TestForgeApprovalPolicyResource_Update_PolicyGoneWritesNothing(t *testing.T) {
	srv, calls := policyServer(t, http.StatusNotFound, `{"error":{"code":"NOT_FOUND","message":"not found"}}`)
	r := &ForgeApprovalPolicyResource{client: client.NewClient(srv.URL, "key", 5*time.Second)}
	plan := plannedPolicy(t, r)

	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan}, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("Update of a policy that is gone returned no error")
	}
	if summary := resp.Diagnostics.Errors()[0].Summary(); !strings.Contains(summary, "No Longer Exists") {
		t.Errorf("summary = %q, want one that says the policy no longer exists", summary)
	}
	if writes := writesIn(*calls); len(writes) != 0 {
		t.Errorf("wrote %+v after a failed read", writes)
	}
}

// The API can send an empty list. In state that has to be null, or Terraform
// reports an inconsistent result for an omitted argument.
func TestMapApprovalPolicyToState_EmptyListFromTheAPIIsNull(t *testing.T) {
	state := &ForgeApprovalPolicyResourceModel{}
	diags := mapApprovalPolicyToState(context.Background(), &client.ForgeApprovalPolicy{
		ID: "p", Name: "n",
		Conditions: &client.ApprovalConditions{Actions: []string{"x"}, MoldSlugs: []string{}},
	}, state)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !state.MoldSlugs.IsNull() {
		t.Errorf("mold_slugs = %v, want null", state.MoldSlugs)
	}
}

func TestForgeMoldResource_Schema_SchemaJSONIsRequired(t *testing.T) {
	r := NewForgeMoldResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	attr := resp.Schema.Attributes["schema_json"]
	if attr == nil {
		t.Fatal("schema_json attribute not found")
	}
	if !attr.IsRequired() {
		t.Error("schema_json should be required: Shoehorn refuses a mold without an input schema")
	}
}
