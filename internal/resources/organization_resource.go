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
	_ resource.Resource                = &OrganizationResource{}
	_ resource.ResourceWithConfigure   = &OrganizationResource{}
	_ resource.ResourceWithImportState = &OrganizationResource{}
)

// organizationID is the fixed id of the one organization.
const organizationID = "organization"

// OrganizationResource sets the name at the top of the org chart.
type OrganizationResource struct {
	client *client.Client
}

// OrganizationResourceModel describes the resource data model.
type OrganizationResourceModel struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
}

// NewOrganizationResource creates a new organization resource.
func NewOrganizationResource() resource.Resource {
	return &OrganizationResource{}
}

func (r *OrganizationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization"
}

func (r *OrganizationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Sets the organization name at the top of the Shoehorn org chart. There is one per install; destroying it clears the name, and the org chart shows your licensee's name instead. Needs Shoehorn 0.7.1 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Always `organization`.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The organization name, 1 to 80 characters, with no space at either end.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 80),
					stringvalidator.RegexMatches(trimmed, "can't start or end with a space"),
				},
			},
		},
	}
}

func (r *OrganizationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// fill sets the model from what Shoehorn holds. It reports false when no saved name is left:
// someone cleared it outside Terraform and the org chart shows the fallback.
func (m *OrganizationResourceModel) fill(o *client.Organization) bool {
	if !o.Saved() {
		return false
	}
	m.ID = types.StringValue(organizationID)
	m.Name = types.StringValue(o.Name)
	return true
}

// apply saves the name and reads it back into the model.
func (r *OrganizationResource) apply(ctx context.Context, m *OrganizationResourceModel) (string, error) {
	if err := r.client.SetOrganizationName(ctx, m.Name.ValueString()); err != nil {
		return "Error Setting Organization Name", errors.New(orgChartRefusal(err))
	}
	o, err := r.client.GetOrganization(ctx)
	if err != nil {
		return "Error Reading Organization", fmt.Errorf("set the organization name but couldn't read it back (run apply again): %w", err)
	}
	if !m.fill(o) {
		return "Error Reading Organization", errors.New("sent the organization name but Shoehorn doesn't show it as saved; run apply again")
	}
	return "", nil
}

func (r *OrganizationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan OrganizationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if summary, err := r.apply(ctx, &plan); err != nil {
		resp.Diagnostics.AddError(summary, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *OrganizationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state OrganizationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	o, err := r.client.GetOrganization(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Organization", err.Error())
		return
	}
	if !state.fill(o) {
		tflog.Warn(ctx, "organization name was cleared outside Terraform, removing from state")
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *OrganizationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan OrganizationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if summary, err := r.apply(ctx, &plan); err != nil {
		resp.Diagnostics.AddError(summary, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete clears the name; the org chart falls back to the licensee's name.
func (r *OrganizationResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.client.SetOrganizationName(ctx, ""); err != nil {
		resp.Diagnostics.AddError("Error Clearing Organization Name", err.Error())
	}
}

// ImportState takes the id `organization`.
func (r *OrganizationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Invalid Import ID", fmt.Sprintf("Import the organization with the id %q.", organizationID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), organizationID)...)
}
