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

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

type teamCall struct {
	method, path string
	body         map[string]any
}

// teamServer stands in for Shoehorn's admin team API. GET returns the given memberships; PATCH
// answers patchStatus (200 echoes the member back); PUT returns the team.
func teamServer(t *testing.T, members string, patchStatus int) (*httptest.Server, *[]teamCall) {
	t.Helper()
	calls := &[]teamCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		call := teamCall{method: r.Method, path: r.URL.Path}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &call.body); err != nil {
				t.Errorf("request body is not JSON: %v", err)
			}
		}
		*calls = append(*calls, call)

		w.Header().Set("Content-Type", "application/json")
		team := `{"id":"t-1","name":"Payments","slug":"payments","is_active":true}`
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"team":`+team+`,"members":`+members+`}`)
		case http.MethodPatch:
			w.WriteHeader(patchStatus)
			if patchStatus == http.StatusOK {
				id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
				_, _ = io.WriteString(w, `{"member":{"id":"`+id+`","role":"`+call.body["role"].(string)+`"}}`)
			}
		default:
			_, _ = io.WriteString(w, `{"team":`+team+`}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

func teamResourceFor(srv *httptest.Server) *TeamResource {
	return &TeamResource{client: client.NewClient(srv.URL, "key", 5*time.Second)}
}

func teamModel(members, metadata string) *TeamResourceModel {
	m := &TeamResourceModel{
		ID: types.StringValue("t-1"), Name: types.StringValue("Payments"), Slug: types.StringValue("payments"),
		DisplayName: types.StringNull(), Description: types.StringNull(),
		Metadata: types.StringNull(), Members: types.StringNull(),
		IsActive: types.BoolValue(true), MemberCount: types.Int64Value(2),
		CreatedAt: types.StringNull(), UpdatedAt: types.StringNull(),
	}
	if members != "" {
		m.Members = types.StringValue(members)
	}
	if metadata != "" {
		m.Metadata = types.StringValue(metadata)
	}
	return m
}

// runTeamUpdate applies plan over state and returns the diagnostics and the stored state.
func runTeamUpdate(t *testing.T, r *TeamResource, state, plan *TeamResourceModel) (diag.Diagnostics, *TeamResourceModel) {
	t.Helper()
	ctx := context.Background()
	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

	tfState := tfsdk.State{Schema: schemaResp.Schema}
	if diags := tfState.Set(ctx, state); diags.HasError() {
		t.Fatalf("build state: %v", diags)
	}
	tfPlan := tfsdk.Plan{Schema: schemaResp.Schema}
	if diags := tfPlan.Set(ctx, plan); diags.HasError() {
		t.Fatalf("build plan: %v", diags)
	}

	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: schemaResp.Schema}}
	r.Update(ctx, resource.UpdateRequest{Plan: tfPlan, State: tfState}, resp)

	got := &TeamResourceModel{}
	if !resp.State.Raw.IsNull() {
		if diags := resp.State.Get(ctx, got); diags.HasError() {
			t.Fatalf("read state: %v", diags)
		}
	}
	return resp.Diagnostics, got
}

func methodsOf(calls []teamCall) []string {
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.method + " " + c.path
	}
	return out
}

const anaAndBo = `[{"id":"mem-ana","team_id":"t-1","user_id":"ana","role":"member"},{"id":"mem-bo","team_id":"t-1","user_id":"bo","role":"member"}]`

// P1: a changed role used to go out as add_members, which Shoehorn skips for an existing member,
// so it never applied and the plan drifted. It is now changed in place, by membership id.
func TestTeamResource_Update_ChangesARoleInPlace(t *testing.T) {
	srv, calls := teamServer(t, anaAndBo, http.StatusOK)
	r := teamResourceFor(srv)

	state := teamModel(`[{"user_id":"ana","role":"member"},{"user_id":"bo","role":"member"}]`, "")
	plan := teamModel(`[{"user_id":"ana","role":"manager"},{"user_id":"bo","role":"member"}]`, "")
	diags, got := runTeamUpdate(t, r, state, plan)

	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	want := []string{"PUT /api/v1/admin/teams/t-1", "GET /api/v1/admin/teams/t-1", "PATCH /api/v1/admin/teams/t-1/members/mem-ana"}
	if gotCalls := methodsOf(*calls); strings.Join(gotCalls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", gotCalls, want)
	}
	put := (*calls)[0].body
	if _, ok := put["add_members"]; ok {
		t.Errorf("a role change must not be sent as add_members: %v", put)
	}
	if _, ok := put["remove_members"]; ok {
		t.Errorf("nobody is removed: %v", put)
	}
	if role := (*calls)[2].body["role"]; role != "manager" {
		t.Errorf("PATCH role = %v, want manager", role)
	}
	if got.Members.ValueString() != plan.Members.ValueString() {
		t.Errorf("state members = %s, want the plan's", got.Members.ValueString())
	}
}

// Adds, removes and field changes still go in the one PUT; the team is read and patched only
// when a role changed.
func TestTeamResource_Update_NoRoleChangeMakesNoExtraCalls(t *testing.T) {
	srv, calls := teamServer(t, anaAndBo, http.StatusOK)
	r := teamResourceFor(srv)

	state := teamModel(`[{"user_id":"ana","role":"member"},{"user_id":"bo","role":"member"}]`, "")
	plan := teamModel(`[{"user_id":"ana","role":"member"},{"user_id":"cy","role":"manager"}]`, "")
	diags, _ := runTeamUpdate(t, r, state, plan)

	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if gotCalls := methodsOf(*calls); len(gotCalls) != 1 || gotCalls[0] != "PUT /api/v1/admin/teams/t-1" {
		t.Fatalf("calls = %v, want one PUT", gotCalls)
	}
	put := (*calls)[0].body
	adds, _ := put["add_members"].([]any)
	if len(adds) != 1 || adds[0].(map[string]any)["user_id"] != "cy" || adds[0].(map[string]any)["role"] != "manager" {
		t.Errorf("add_members = %v, want only cy as manager", put["add_members"])
	}
	if removes, _ := put["remove_members"].([]any); len(removes) != 1 || removes[0] != "bo" {
		t.Errorf("remove_members = %v, want only bo", put["remove_members"])
	}
}

// On a Shoehorn release without the endpoint the apply fails and says what to do, instead of
// reporting success while the role stays as it was.
func TestTeamResource_Update_RoleChangeOnAnOlderShoehornIsAnError(t *testing.T) {
	srv, _ := teamServer(t, anaAndBo, http.StatusMethodNotAllowed)
	r := teamResourceFor(srv)

	state := teamModel(`[{"user_id":"ana","role":"member"}]`, "")
	plan := teamModel(`[{"user_id":"ana","role":"manager"}]`, "")
	diags, _ := runTeamUpdate(t, r, state, plan)

	if !diags.HasError() {
		t.Fatal("want an error")
	}
	detail := diags.Errors()[0].Detail()
	for _, want := range []string{"ana", "Upgrade Shoehorn", "remove the member"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail %q doesn't mention %q", detail, want)
		}
	}
}

// A member Terraform names by an id Shoehorn stores differently can't be matched; say so rather
// than patching someone else or nobody.
func TestTeamResource_Update_RoleChangeForAnUnknownMembershipIsAnError(t *testing.T) {
	srv, calls := teamServer(t, `[{"id":"mem-x","user_id":"zitadel|ana","role":"member"}]`, http.StatusOK)
	r := teamResourceFor(srv)

	state := teamModel(`[{"user_id":"ana","role":"member"}]`, "")
	plan := teamModel(`[{"user_id":"ana","role":"manager"}]`, "")
	diags, _ := runTeamUpdate(t, r, state, plan)

	if !diags.HasError() {
		t.Fatal("want an error")
	}
	if !strings.Contains(diags.Errors()[0].Detail(), `"ana"`) {
		t.Errorf("detail should name the user: %q", diags.Errors()[0].Detail())
	}
	for _, c := range *calls {
		if c.method == http.MethodPatch {
			t.Errorf("nothing may be patched: %v", methodsOf(*calls))
		}
	}
}

// F9: Shoehorn now keeps manager_user_ids whatever an update sends, so a change to it in
// metadata is called out.
func TestTeamResource_Update_WarnsThatManagerListInMetadataIsIgnored(t *testing.T) {
	srv, _ := teamServer(t, `[]`, http.StatusOK)
	r := teamResourceFor(srv)

	state := teamModel("", `{"lead":"a"}`)
	plan := teamModel("", `{"lead":"a","manager_user_ids":["ana"]}`)
	diags, _ := runTeamUpdate(t, r, state, plan)

	if diags.HasError() {
		t.Fatalf("unexpected errors: %v", diags)
	}
	if len(diags.Warnings()) != 1 || !strings.Contains(diags.Warnings()[0].Summary(), "manager_user_ids") {
		t.Errorf("want one warning about manager_user_ids, got %v", diags)
	}
}

// Shoehorn ignores the planned list and answers with its own. State must still equal the plan,
// or Terraform fails the apply with "Provider produced inconsistent result after apply".
func TestTeamResource_Update_StateMatchesThePlannedManagerList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"team":{"id":"t-1","name":"Payments","slug":"payments","metadata":{"lead":"a","manager_user_ids":["ana","bo"]}}}`)
	}))
	t.Cleanup(srv.Close)
	r := teamResourceFor(srv)

	state := teamModel("", `{"lead":"a","manager_user_ids":["ana","bo"]}`)
	plan := teamModel("", `{"lead":"a","manager_user_ids":["ana"]}`)
	diags, got := runTeamUpdate(t, r, state, plan)

	if diags.HasError() {
		t.Fatalf("unexpected errors: %v", diags)
	}
	if got.Metadata.ValueString() != plan.Metadata.ValueString() {
		t.Errorf("state metadata = %s, want the plan's %s", got.Metadata.ValueString(), plan.Metadata.ValueString())
	}
}

func TestComputeMemberDiff_RoleChangeIsSeparate(t *testing.T) {
	state := types.StringValue(`[{"user_id":"ana","role":"member"},{"user_id":"bo","role":"manager"}]`)
	plan := types.StringValue(`[{"user_id":"ana","role":"manager"},{"user_id":"bo","role":"manager"},{"user_id":"cy"}]`)

	adds, removes, roleChanges := computeMemberDiff(state, plan)

	if len(adds) != 1 || adds[0].UserID != "cy" {
		t.Errorf("adds = %+v, want only cy", adds)
	}
	if len(removes) != 0 {
		t.Errorf("removes = %v, want none", removes)
	}
	if len(roleChanges) != 1 || roleChanges[0].UserID != "ana" || roleChanges[0].Role != "manager" {
		t.Errorf("roleChanges = %+v, want ana to manager", roleChanges)
	}
}

// A member configured without a role keeps whatever role Shoehorn has; Shoehorn rejects a blank
// role, and sending nothing is what the provider did before.
func TestComputeMemberDiff_NoRoleConfiguredChangesNothing(t *testing.T) {
	state := types.StringValue(`[{"user_id":"ana","role":"manager"}]`)
	plan := types.StringValue(`[{"user_id":"ana"}]`)

	adds, removes, roleChanges := computeMemberDiff(state, plan)

	if len(adds)+len(removes)+len(roleChanges) != 0 {
		t.Errorf("adds = %+v, removes = %v, roleChanges = %+v, want nothing", adds, removes, roleChanges)
	}
}

// F9: the manager list is Shoehorn's and Terraform doesn't manage it. Shoehorn's value never
// reaches state: when the configuration names the key, state keeps the configured value, so a
// team whose managers change in the UI shows no diff and an apply stays consistent with the plan.
func TestMapTeamToState_ManagerListOnlyWhenConfigured(t *testing.T) {
	team := &client.Team{ID: "t-1", Name: "Payments", Slug: "payments",
		Metadata: map[string]any{"lead": "a", "manager_user_ids": []any{"ana"}}}

	for name, tc := range map[string]struct{ prior, want string }{
		"configured without it":      {`{"lead":"a"}`, `{"lead":"a"}`},
		"configured with it":         {`{"lead":"a","manager_user_ids":["bo"]}`, `{"lead":"a","manager_user_ids":["bo"]}`},
		"not configured (or import)": {"", `{"lead":"a"}`},
	} {
		t.Run(name, func(t *testing.T) {
			state := teamModel("", tc.prior)
			mapTeamToState(team, state)
			if got := state.Metadata.ValueString(); got != tc.want {
				t.Errorf("metadata = %s, want %s", got, tc.want)
			}
		})
	}

	t.Run("only the manager list on the server and none configured is null", func(t *testing.T) {
		state := teamModel("", "")
		mapTeamToState(&client.Team{ID: "t-1", Metadata: map[string]any{"manager_user_ids": []any{"ana"}}}, state)
		if !state.Metadata.IsNull() {
			t.Errorf("metadata = %s, want null", state.Metadata.ValueString())
		}
	})
}
