package resources

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

var (
	_ resource.Resource                = &TeamPlacementResource{}
	_ resource.ResourceWithConfigure   = &TeamPlacementResource{}
	_ resource.ResourceWithImportState = &TeamPlacementResource{}
)

// TeamPlacementResource puts a team in a department or under another team in the org chart.
type TeamPlacementResource struct {
	client *client.Client
}

// TeamPlacementResourceModel describes the resource data model.
type TeamPlacementResourceModel struct {
	ID           types.String `tfsdk:"id"`
	TeamID       types.String `tfsdk:"team_id"`
	DepartmentID types.String `tfsdk:"department_id"`
	ParentTeamID types.String `tfsdk:"parent_team_id"`
}

// NewTeamPlacementResource creates a new team placement resource.
func NewTeamPlacementResource() resource.Resource {
	return &TeamPlacementResource{}
}

func (r *TeamPlacementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_placement"
}

func (r *TeamPlacementResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Places a team in the Shoehorn org chart: in a department, under another team, or at the top level. Works for any team, including teams synced from your identity provider. Needs Shoehorn 0.7.1 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The team's id.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"team_id": schema.StringAttribute{
				Description: "The id of the team to place. Changing it places a different team.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"department_id": schema.StringAttribute{
				Description: "The department the team sits in. Leave out both this and `parent_team_id` for the top level.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringvalidator.ConflictsWith(path.MatchRoot("parent_team_id")),
				},
			},
			"parent_team_id": schema.StringAttribute{
				Description: "The team this one sits under. It belongs to that team's department.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringvalidator.ConflictsWith(path.MatchRoot("department_id")),
				},
			},
		},
	}
}

func (r *TeamPlacementResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T", req.ProviderData))
		return
	}
	r.client = c
}

// placement is what the API takes for this model.
func (m TeamPlacementResourceModel) placement() client.TeamPlacement {
	return client.TeamPlacement{TeamID: m.TeamID.ValueString(), DepartmentID: optional(m.DepartmentID), ParentTeamID: optional(m.ParentTeamID)}
}

// fill sets the model from what Shoehorn holds.
func (m *TeamPlacementResourceModel) fill(p *client.TeamPlacement) {
	m.ID = types.StringValue(p.TeamID)
	m.TeamID = types.StringValue(p.TeamID)
	m.DepartmentID = types.StringPointerValue(p.DepartmentID)
	m.ParentTeamID = types.StringPointerValue(p.ParentTeamID)
}

func optional(v types.String) *string {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return nil
	}
	s := v.ValueString()
	return &s
}

// apply saves the placement and reads it back into the model; it returns an error summary and detail, or "".
func (r *TeamPlacementResource) apply(ctx context.Context, m *TeamPlacementResourceModel) (summary, detail string) {
	p := m.placement()
	if err := r.client.SetTeamPlacement(ctx, p); err != nil {
		return "Error Placing Team", orgChartRefusal(err)
	}
	got, err := r.client.GetTeamPlacement(ctx, p.TeamID)
	if err != nil {
		return "Error Reading Team Placement", fmt.Sprintf("Placed team %s but couldn't read it back: %s", p.TeamID, err)
	}
	m.fill(got)
	return "", ""
}

func (r *TeamPlacementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan TeamPlacementResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Debug(ctx, "placing team", map[string]any{"team_id": plan.TeamID.ValueString()})
	if summary, detail := r.apply(ctx, &plan); summary != "" {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TeamPlacementResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state TeamPlacementResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.GetTeamPlacement(ctx, state.TeamID.ValueString())
	// Only a team missing from the chart leaves state; a 404 from an older Shoehorn is an error.
	if errors.Is(err, client.ErrNotFound) {
		tflog.Warn(ctx, "team not found, removing its placement from state", map[string]any{"team_id": state.TeamID.ValueString()})
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Team Placement", err.Error())
		return
	}
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *TeamPlacementResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan TeamPlacementResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if summary, detail := r.apply(ctx, &plan); summary != "" {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete moves the team to the top level; the team itself stays.
func (r *TeamPlacementResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state TeamPlacementResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.SetTeamPlacement(ctx, client.TeamPlacement{TeamID: state.TeamID.ValueString()})
	if isUnknownTeam(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Removing Team Placement", err.Error())
	}
}

// ImportState takes the team id.
func (r *TeamPlacementResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_id"), req.ID)...)
}
