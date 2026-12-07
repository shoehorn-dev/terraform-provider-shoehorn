package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

var (
	_ resource.Resource                = &TeamResource{}
	_ resource.ResourceWithImportState = &TeamResource{}
)

// TeamResource defines the resource implementation.
type TeamResource struct {
	client *client.Client
}

// TeamResourceModel describes the resource data model.
type TeamResourceModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	DisplayName types.String `tfsdk:"display_name"`
	Slug        types.String `tfsdk:"slug"`
	Description types.String `tfsdk:"description"`
	Metadata    types.String `tfsdk:"metadata"`
	Members     types.String `tfsdk:"members"`
	IsActive    types.Bool   `tfsdk:"is_active"`
	MemberCount types.Int64  `tfsdk:"member_count"`
	CreatedAt   types.String `tfsdk:"created_at"`
	UpdatedAt   types.String `tfsdk:"updated_at"`
}

// NewTeamResource creates a new team resource.
func NewTeamResource() resource.Resource {
	return &TeamResource{}
}

func (r *TeamResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (r *TeamResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Shoehorn team.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The unique identifier of the team.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The name of the team.",
				Required:    true,
			},
			"display_name": schema.StringAttribute{
				Description: "The display name of the team.",
				Optional:    true,
				Computed:    true,
			},
			"slug": schema.StringAttribute{
				Description: "The unique slug for the team.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"description": schema.StringAttribute{
				Description: "A description of the team.",
				Optional:    true,
			},
			"metadata": schema.StringAttribute{
				Description: "JSON-encoded metadata for the team. Shoehorn keeps `manager_user_ids` itself and ignores changes to it here. Terraform doesn't read it back, so a manager change made in Shoehorn doesn't show as a diff.",
				Optional:    true,
			},
			"members": schema.StringAttribute{
				Description: "JSON-encoded array of team members. Each member has user_id (required) and optional role (e.g., manager, admin, member). Changing a member's role needs Shoehorn 0.7.1 or later. A member without a role keeps the one they have.",
				Optional:    true,
			},
			"is_active": schema.BoolAttribute{
				Description: "Whether the team is active.",
				Computed:    true,
			},
			"member_count": schema.Int64Attribute{
				Description: "The number of members in the team.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description: "The creation timestamp.",
				Computed:    true,
			},
			"updated_at": schema.StringAttribute{
				Description: "The last update timestamp.",
				Computed:    true,
			},
		},
	}
}

func (r *TeamResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T", req.ProviderData),
		)
		return
	}

	r.client = c
}

func (r *TeamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Debug(ctx, "creating team")

	var plan TeamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createReq := client.CreateTeamRequest{
		Name:        plan.Name.ValueString(),
		Slug:        plan.Slug.ValueString(),
		DisplayName: plan.DisplayName.ValueString(),
		Description: plan.Description.ValueString(),
	}

	if !plan.Metadata.IsNull() && !plan.Metadata.IsUnknown() {
		var metadata map[string]interface{}
		if err := json.Unmarshal([]byte(plan.Metadata.ValueString()), &metadata); err != nil {
			resp.Diagnostics.AddError("Invalid Metadata", fmt.Sprintf("Failed to parse metadata JSON: %s", err))
			return
		}
		createReq.Metadata = metadata
	}

	team, err := r.client.CreateTeam(ctx, createReq)
	if err != nil {
		if client.IsAlreadyExists(err) {
			resp.Diagnostics.AddError(
				"Team Already Exists",
				fmt.Sprintf("A team with slug %q already exists. Use `terraform import shoehorn_team.<name> <team-id>` to adopt it.", plan.Slug.ValueString()),
			)
			return
		}
		resp.Diagnostics.AddError("Error Creating Team", fmt.Sprintf("Could not create team: %s", err))
		return
	}

	// Save planned members before mapTeamToState overwrites them
	plannedMembers := plan.Members

	// Save partial state immediately so the team is tracked even if member addition fails
	mapTeamToState(team, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Add members if specified (use saved plan value, not the overwritten one)
	if !plannedMembers.IsNull() && !plannedMembers.IsUnknown() {
		var members []client.AddMemberRequest
		if err := json.Unmarshal([]byte(plannedMembers.ValueString()), &members); err != nil {
			resp.Diagnostics.AddError("Invalid Members JSON", fmt.Sprintf("Team was created but members could not be parsed: %s. Fix the members JSON configuration and run terraform apply again.", err))
			return
		}
		if len(members) > 0 {
			updateReq := client.UpdateTeamRequest{
				Name:       team.Name,
				AddMembers: members,
			}
			team, err = r.client.UpdateTeam(ctx, team.ID, updateReq)
			if err != nil {
				resp.Diagnostics.AddError("Error Adding Members", fmt.Sprintf("Team was created but members could not be added: %s. Run terraform apply again to retry.", err))
				return
			}
			// Update state with members; preserve planned members if API omits them
			mapTeamToState(team, &plan)
			if plan.Members.IsNull() && !plannedMembers.IsNull() {
				plan.Members = plannedMembers
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		}
	}
}

func (r *TeamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Debug(ctx, "reading team")

	var state TeamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	prevMembers := state.Members

	team, err := r.client.GetTeam(ctx, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			tflog.Warn(ctx, "team not found, removing from state", map[string]any{"id": state.ID.ValueString()})
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Team", fmt.Sprintf("Could not read team %s: %s", state.ID.ValueString(), err))
		return
	}

	mapTeamToState(team, &state)

	// Preserve original members order if semantically equivalent
	if !prevMembers.IsNull() && !state.Members.IsNull() {
		if membersEquivalent(prevMembers.ValueString(), state.Members.ValueString()) {
			state.Members = prevMembers
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *TeamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Debug(ctx, "updating team")

	var plan TeamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state TeamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq := client.UpdateTeamRequest{
		Name:        plan.Name.ValueString(),
		DisplayName: plan.DisplayName.ValueString(),
		Description: plan.Description.ValueString(),
	}

	if !plan.Metadata.IsNull() && !plan.Metadata.IsUnknown() {
		var metadata map[string]interface{}
		if err := json.Unmarshal([]byte(plan.Metadata.ValueString()), &metadata); err != nil {
			resp.Diagnostics.AddError("Invalid Metadata", fmt.Sprintf("Failed to parse metadata JSON: %s", err))
			return
		}
		updateReq.Metadata = metadata
		if managerListChanged(state.Metadata, metadata) {
			resp.Diagnostics.AddAttributeWarning(path.Root("metadata"),
				"manager_user_ids in metadata is ignored",
				"Shoehorn keeps a team's manager list itself and ignores changes to it in metadata. "+
					`Give the member role = "manager" in members instead.`)
		}
	}

	// Compute member diff
	addMembers, removeMembers, roleChanges := computeMemberDiff(state.Members, plan.Members)
	updateReq.AddMembers = addMembers
	updateReq.RemoveMembers = removeMembers

	team, err := r.client.UpdateTeam(ctx, state.ID.ValueString(), updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating Team", fmt.Sprintf("Could not update team %s: %s", state.ID.ValueString(), err))
		return
	}

	if len(roleChanges) > 0 && !r.changeMemberRoles(ctx, state.ID.ValueString(), roleChanges, &resp.Diagnostics) {
		return
	}

	plannedMembers := plan.Members
	mapTeamToState(team, &plan)
	if plan.Members.IsNull() && !plannedMembers.IsNull() {
		plan.Members = plannedMembers
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TeamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Debug(ctx, "deleting team")

	var state TeamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteTeam(ctx, state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error Deleting Team", fmt.Sprintf("Could not delete team %s: %s", state.ID.ValueString(), err))
		return
	}
}

func (r *TeamResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func mapTeamToState(team *client.Team, state *TeamResourceModel) {
	state.ID = types.StringValue(team.ID)
	state.Name = types.StringValue(team.Name)
	state.Slug = types.StringValue(team.Slug)
	state.IsActive = types.BoolValue(team.IsActive)
	state.MemberCount = types.Int64Value(int64(team.MemberCount))

	state.DisplayName = preserveOrNull(team.DisplayName, state.DisplayName)
	state.Description = preserveOrNull(team.Description, state.Description)
	state.CreatedAt = stringValueOrNull(team.CreatedAt)
	state.UpdatedAt = stringValueOrNull(team.UpdatedAt)

	// Shoehorn owns the manager list and ignores it on update, so its value never reaches state.
	// When the configuration names the key, state keeps the configured value: no diff when the
	// managers change in Shoehorn, and an apply stays consistent with its plan.
	metadata := make(map[string]interface{}, len(team.Metadata))
	for k, v := range team.Metadata {
		if k != managerListKey {
			metadata[k] = v
		}
	}
	if configured, ok := metadataValue(state.Metadata, managerListKey); ok {
		metadata[managerListKey] = configured
	}
	if len(metadata) > 0 {
		metadataJSON, err := json.Marshal(metadata)
		if err == nil {
			state.Metadata = types.StringValue(string(metadataJSON))
		}
	} else {
		state.Metadata = types.StringNull()
	}

	// Map members from API response to terraform state
	if len(team.Members) > 0 {
		type tfMember struct {
			UserID string `json:"user_id"`
			Role   string `json:"role,omitempty"`
		}
		tfMembers := make([]tfMember, len(team.Members))
		for i, m := range team.Members {
			tfMembers[i] = tfMember{
				UserID: m.UserID,
				Role:   m.Role,
			}
		}
		membersJSON, err := json.Marshal(tfMembers)
		if err == nil {
			state.Members = types.StringValue(string(membersJSON))
		}
	} else {
		state.Members = types.StringNull()
	}
}

// tfMemberEntry represents a member entry in terraform config.
type tfMemberEntry struct {
	UserID string `json:"user_id"`
	Role   string `json:"role,omitempty"`
}

// managerListKey is the team metadata key Shoehorn keeps for itself: PUT /admin/teams/{id}
// ignores changes to it.
const managerListKey = "manager_user_ids"

// metadataValue returns the value of key in a JSON metadata attribute, and whether it is there.
func metadataValue(metadataAttr types.String, key string) (interface{}, bool) {
	if metadataAttr.IsNull() || metadataAttr.IsUnknown() {
		return nil, false
	}
	var metadata map[string]interface{}
	if err := json.Unmarshal([]byte(metadataAttr.ValueString()), &metadata); err != nil {
		return nil, false
	}
	v, ok := metadata[key]
	return v, ok
}

// managerListChanged reports whether the planned metadata changes the manager list from what
// the state holds.
func managerListChanged(stateMetadata types.String, planned map[string]interface{}) bool {
	want, ok := planned[managerListKey]
	if !ok {
		return false
	}
	var current map[string]interface{}
	if !stateMetadata.IsNull() && !stateMetadata.IsUnknown() {
		if err := json.Unmarshal([]byte(stateMetadata.ValueString()), &current); err != nil {
			return true
		}
	}
	return !reflect.DeepEqual(current[managerListKey], want)
}

// changeMemberRoles sets each changed role in place, by membership id, and reports whether all
// of them succeeded.
func (r *TeamResource) changeMemberRoles(ctx context.Context, teamID string, changes []tfMemberEntry, diags *diag.Diagnostics) bool {
	team, err := r.client.GetTeam(ctx, teamID)
	if err != nil {
		diags.AddError("Error Changing Member Role", fmt.Sprintf("Could not read the members of team %s: %s", teamID, err))
		return false
	}
	memberIDs := make(map[string]string, len(team.Members))
	for _, m := range team.Members {
		memberIDs[m.UserID] = m.ID
	}

	for _, change := range changes {
		memberID, ok := memberIDs[change.UserID]
		if !ok {
			diags.AddError("Error Changing Member Role", fmt.Sprintf(
				"Couldn't find %q among the members of team %s, so their role wasn't changed. "+
					"Use the user_id Shoehorn lists for them.", change.UserID, teamID))
			return false
		}
		tflog.Debug(ctx, "changing team member role", map[string]any{"team_id": teamID, "member_id": memberID, "role": change.Role})
		if _, err := r.client.UpdateTeamMemberRole(ctx, teamID, memberID, change.Role); err != nil {
			if errors.Is(err, client.ErrMemberRoleChangeUnsupported) {
				diags.AddError("Can't Change Member Role", fmt.Sprintf(
					"This Shoehorn version can't change a team member's role, so %q keeps their current role. "+
						"Upgrade Shoehorn, or remove the member in one apply and add them back with the new role in the next.",
					change.UserID))
				return false
			}
			diags.AddError("Error Changing Member Role", fmt.Sprintf(
				"Could not change the role of %q in team %s: %s", change.UserID, teamID, err))
			return false
		}
	}
	return true
}

// computeMemberDiff computes the operations needed to go from the current state to the plan:
// members to add, user ids to remove, and members whose role changes. A role change is sent
// separately because Shoehorn skips adding someone who is already a member. A member planned
// without a role keeps the role they have.
func computeMemberDiff(stateMembersAttr, planMembersAttr types.String) ([]client.AddMemberRequest, []string, []tfMemberEntry) {
	var stateMembers, planMembers []tfMemberEntry

	if !stateMembersAttr.IsNull() && !stateMembersAttr.IsUnknown() {
		json.Unmarshal([]byte(stateMembersAttr.ValueString()), &stateMembers)
	}
	if !planMembersAttr.IsNull() && !planMembersAttr.IsUnknown() {
		json.Unmarshal([]byte(planMembersAttr.ValueString()), &planMembers)
	}

	// Build maps for comparison
	stateMap := make(map[string]string, len(stateMembers))
	for _, m := range stateMembers {
		stateMap[m.UserID] = m.Role
	}
	planMap := make(map[string]string, len(planMembers))
	for _, m := range planMembers {
		planMap[m.UserID] = m.Role
	}

	// Members to add (in plan but not in state) and role changes (in both, role differs)
	var addMembers []client.AddMemberRequest
	var roleChanges []tfMemberEntry
	for _, m := range planMembers {
		existingRole, exists := stateMap[m.UserID]
		switch {
		case !exists:
			addMembers = append(addMembers, client.AddMemberRequest{
				UserID: m.UserID,
				Role:   m.Role,
			})
		case m.Role != "" && existingRole != m.Role:
			roleChanges = append(roleChanges, m)
		}
	}

	// Members to remove: in state but not in plan
	var removeMembers []string
	for _, m := range stateMembers {
		if _, exists := planMap[m.UserID]; !exists {
			removeMembers = append(removeMembers, m.UserID)
		}
	}

	return addMembers, removeMembers, roleChanges
}

// membersEquivalent checks if two members JSON strings contain the same set of members
// regardless of ordering.
func membersEquivalent(a, b string) bool {
	var membersA, membersB []tfMemberEntry
	if err := json.Unmarshal([]byte(a), &membersA); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(b), &membersB); err != nil {
		return false
	}
	if len(membersA) != len(membersB) {
		return false
	}
	setA := make(map[string]bool, len(membersA))
	for _, m := range membersA {
		setA[m.UserID+"|"+m.Role] = true
	}
	for _, m := range membersB {
		if !setA[m.UserID+"|"+m.Role] {
			return false
		}
	}
	return true
}
