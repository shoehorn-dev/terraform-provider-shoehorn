package resources

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

var (
	_ resource.Resource                = &DepartmentResource{}
	_ resource.ResourceWithImportState = &DepartmentResource{}
)

// DepartmentResource manages one org chart department.
type DepartmentResource struct {
	client *client.Client
}

// DepartmentResourceModel describes the resource data model.
type DepartmentResourceModel struct {
	ID                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	Description        types.String `tfsdk:"description"`
	ParentDepartmentID types.String `tfsdk:"parent_department_id"`
	ManagerUserIDs     types.Set    `tfsdk:"manager_user_ids"`
}

// NewDepartmentResource creates a new department resource.
func NewDepartmentResource() resource.Resource {
	return &DepartmentResource{}
}

func (r *DepartmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_department"
}

func (r *DepartmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a department in the Shoehorn org chart. A department groups teams and other departments and has managers, but no members of its own. Needs Shoehorn 0.7.1 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The department's id.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The department's name, 1 to 80 characters. Two departments can't share a name, ignoring case.",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "What the department does, up to 2,000 characters.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"parent_department_id": schema.StringAttribute{
				Description: "The id of the department this one sits under. Leave it out for the top level.",
				Optional:    true,
			},
			"manager_user_ids": schema.SetAttribute{
				Description: "User ids of the department's managers, up to 50. Leave it out for none.",
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
			},
		},
	}
}

func (r *DepartmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// input is what the API takes for this model.
func (m DepartmentResourceModel) input(ctx context.Context) (client.DepartmentInput, diag.Diagnostics) {
	in := client.DepartmentInput{Name: m.Name.ValueString(), Description: m.Description.ValueString(), ManagerUserIDs: []string{}}
	if !m.ParentDepartmentID.IsNull() && !m.ParentDepartmentID.IsUnknown() && m.ParentDepartmentID.ValueString() != "" {
		parent := m.ParentDepartmentID.ValueString()
		in.ParentDepartmentID = &parent
	}
	var diags diag.Diagnostics
	if !m.ManagerUserIDs.IsNull() && !m.ManagerUserIDs.IsUnknown() {
		diags = m.ManagerUserIDs.ElementsAs(ctx, &in.ManagerUserIDs, false)
	}
	return in, diags
}

// fill sets the model from what Shoehorn holds.
func (m *DepartmentResourceModel) fill(_ context.Context, d *client.Department) diag.Diagnostics {
	m.ID = types.StringValue(d.ID)
	m.Name = types.StringValue(d.Name)
	m.Description = types.StringValue(d.Description)
	m.ParentDepartmentID = types.StringNull()
	if d.ParentDepartmentID != nil && *d.ParentDepartmentID != "" {
		m.ParentDepartmentID = types.StringValue(*d.ParentDepartmentID)
	}
	values := make([]attr.Value, 0, len(d.ManagerUserIDs))
	for _, id := range d.ManagerUserIDs {
		values = append(values, types.StringValue(id))
	}
	set, diags := types.SetValue(types.StringType, values)
	m.ManagerUserIDs = set
	return diags
}

// refusalDetail adds a hint when an older Shoehorn doesn't know departments.
func refusalDetail(err error) string {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && (apiErr.Code == "" || apiErr.Code == "INVALID_REQUEST" || apiErr.Code == "EMPTY_REQUEST") {
		return fmt.Sprintf("%s. Departments need Shoehorn 0.7.1 or later.", err)
	}
	return err.Error()
}

func (r *DepartmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan DepartmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, diags := plan.input(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Debug(ctx, "creating department", map[string]any{"name": in.Name})
	id, err := r.client.CreateDepartment(ctx, in)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating Department", refusalDetail(err))
		return
	}
	d, err := r.client.GetDepartment(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Department", fmt.Sprintf("Created department %s but couldn't read it back: %s", id, err))
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, d)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *DepartmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state DepartmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, err := r.client.GetDepartment(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		tflog.Warn(ctx, "department not found, removing from state", map[string]any{"id": state.ID.ValueString()})
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Department", err.Error())
		return
	}
	resp.Diagnostics.Append(state.fill(ctx, d)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *DepartmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state DepartmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, diags := plan.input(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if err := r.client.UpdateDepartment(ctx, id, in); err != nil {
		resp.Diagnostics.AddError("Error Updating Department", refusalDetail(err))
		return
	}
	d, err := r.client.GetDepartment(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Department", fmt.Sprintf("Updated department %s but couldn't read it back: %s", id, err))
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, d)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *DepartmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state DepartmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteDepartment(ctx, state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error Deleting Department", err.Error())
	}
}

func (r *DepartmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
