package resources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

var (
	_ resource.Resource                   = &AddonSecretResource{}
	_ resource.ResourceWithConfigure      = &AddonSecretResource{}
	_ resource.ResourceWithImportState    = &AddonSecretResource{}
	_ resource.ResourceWithValidateConfig = &AddonSecretResource{}
)

// maxAddonSecretKeyLength matches the platform's limit on secret names.
const maxAddonSecretKeyLength = 128

// AddonSecretResource manages one secret of an installed addon.
type AddonSecretResource struct {
	client *client.Client
}

// AddonSecretResourceModel describes the resource data model.
type AddonSecretResourceModel struct {
	ID             types.String `tfsdk:"id"`
	AddonSlug      types.String `tfsdk:"addon_slug"`
	Key            types.String `tfsdk:"key"`
	Value          types.String `tfsdk:"value"`
	ValueWO        types.String `tfsdk:"value_wo"`
	ValueWOVersion types.Int64  `tfsdk:"value_wo_version"`
}

// NewAddonSecretResource creates a new addon secret resource.
func NewAddonSecretResource() resource.Resource {
	return &AddonSecretResource{}
}

func (r *AddonSecretResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_addon_secret"
}

func (r *AddonSecretResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Sets one secret of an installed addon, such as an API token it needs. Shoehorn stores it " +
			"encrypted and never returns it. Needs Shoehorn 0.8.0 or later and an API key with the " +
			"`marketplace:write` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "`<addon_slug>/<key>`.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"addon_slug": schema.StringAttribute{
				Description: "The slug of the installed addon. Use `shoehorn_marketplace_installation.<name>.slug` and " +
					"Terraform installs the addon before setting its secrets. Changing it replaces the secret.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"key": schema.StringAttribute{
				Description: "The name of a secret the addon declares. Changing it replaces the secret.",
				Required:    true,
				Validators:  []validator.String{addonSecretKeyValidator{}},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"value": schema.StringAttribute{
				Description: "The secret's value. Terraform saves it in state: on Terraform 1.11 or later, prefer " +
					"`value_wo`. Set `value` or `value_wo`, not both.",
				Optional:  true,
				Sensitive: true,
			},
			"value_wo": schema.StringAttribute{
				Description: "The secret's value, never saved in plan or state. Needs Terraform 1.11 or later and " +
					"`value_wo_version`.",
				Optional:  true,
				WriteOnly: true,
			},
			"value_wo_version": schema.Int64Attribute{
				Description: "Change this number to send `value_wo` again. Terraform can't see a change to " +
					"`value_wo` itself.",
				Optional: true,
			},
		},
	}
}

func (r *AddonSecretResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// ValidateConfig needs exactly one of value and value_wo, and value_wo_version with value_wo.
// An unknown value counts as set.
func (r *AddonSecretResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config AddonSecretResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	hasValue, hasWO, hasVersion := !config.Value.IsNull(), !config.ValueWO.IsNull(), !config.ValueWOVersion.IsNull()

	switch {
	case hasValue && hasWO:
		resp.Diagnostics.AddAttributeError(path.Root("value_wo"), "Two Values for One Secret",
			"Set `value` or `value_wo`, not both.")
	case !hasValue && !hasWO:
		resp.Diagnostics.AddAttributeError(path.Root("value"), "Missing Secret Value",
			"Set `value` or `value_wo`. `value_wo` keeps the secret out of state and needs Terraform 1.11 or later.")
	}
	if hasWO && !hasVersion {
		resp.Diagnostics.AddAttributeError(path.Root("value_wo_version"), "Missing value_wo_version",
			"Set `value_wo_version` to a number, and change it whenever `value_wo` changes. Terraform can't see a change to `value_wo` itself.")
	}
	if hasVersion && !hasWO {
		resp.Diagnostics.AddAttributeError(path.Root("value_wo_version"), "value_wo_version Without value_wo",
			"`value_wo_version` only says when to send `value_wo` again. Remove it, or set `value_wo` instead of `value`.")
	}
}

// secretValue is value from the plan or, when that's null, value_wo from the configuration: a
// write-only value is never in the plan.
func secretValue(ctx context.Context, plan AddonSecretResourceModel, config tfsdk.Config) (string, error) {
	if !plan.Value.IsNull() {
		return plan.Value.ValueString(), nil
	}
	var wo types.String
	if diags := config.GetAttribute(ctx, path.Root("value_wo"), &wo); diags.HasError() {
		return "", fmt.Errorf("read value_wo from the configuration: %v", diags)
	}
	if wo.IsNull() || wo.IsUnknown() {
		return "", errors.New("value_wo has no value in the configuration")
	}
	return wo.ValueString(), nil
}

// set sends the planned secret to Shoehorn and returns the state to save.
func (r *AddonSecretResource) set(ctx context.Context, plan AddonSecretResourceModel, config tfsdk.Config) (AddonSecretResourceModel, string, string) {
	slug, key := plan.AddonSlug.ValueString(), plan.Key.ValueString()
	value, err := secretValue(ctx, plan, config)
	if err != nil {
		return plan, "Error Setting Addon Secret", fmt.Sprintf("Could not set secret %q of addon %q: %s", key, slug, err)
	}
	if err := r.client.SetAddonSecret(ctx, slug, key, value); err != nil {
		if client.IsAddonNotInstalled(err) {
			return plan, "Addon Not Installed", fmt.Sprintf("%q isn't installed in Shoehorn. Install it before setting its secrets. "+
				"If its `shoehorn_marketplace_installation` is in this configuration, set `addon_slug` to that resource's "+
				"`slug` and Terraform installs it first.", slug)
		}
		return plan, "Error Setting Addon Secret", fmt.Sprintf("Could not set secret %q of addon %q: %s", key, slug, err)
	}
	plan.ID = types.StringValue(slug + "/" + key)
	plan.ValueWO = types.StringNull()
	return plan, "", ""
}

func (r *AddonSecretResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AddonSecretResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Debug(ctx, "setting addon secret", map[string]any{"addon_slug": plan.AddonSlug.ValueString(), "key": plan.Key.ValueString()})

	state, summary, detail := r.set(ctx, plan, req.Config)
	if summary != "" {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Read checks that the secret is still set. Shoehorn never returns values, so the value in state
// stays as it is; a secret that's gone, or an addon that's gone, leaves state so the next plan
// sets it again.
func (r *AddonSecretResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state AddonSecretResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	slug, key := state.AddonSlug.ValueString(), state.Key.ValueString()

	keys, err := r.client.ListAddonSecretKeys(ctx, slug)
	if err != nil {
		if client.IsAddonNotInstalled(err) {
			tflog.Warn(ctx, "addon not installed, removing its secret from state", map[string]any{"addon_slug": slug, "key": key})
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Addon Secret", fmt.Sprintf("Could not read secret %q of addon %q: %s", key, slug, err))
		return
	}
	if !slices.Contains(keys, key) {
		tflog.Warn(ctx, "addon secret not set, removing it from state", map[string]any{"addon_slug": slug, "key": key})
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update runs only when value or value_wo_version changed (the other arguments replace the
// resource), so it always sends the value.
func (r *AddonSecretResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan AddonSecretResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Debug(ctx, "replacing addon secret value", map[string]any{"addon_slug": plan.AddonSlug.ValueString(), "key": plan.Key.ValueString()})

	state, summary, detail := r.set(ctx, plan, req.Config)
	if summary != "" {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete removes the secret. An addon that isn't installed has no secrets left: uninstalling
// deleted them.
func (r *AddonSecretResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state AddonSecretResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	slug, key := state.AddonSlug.ValueString(), state.Key.ValueString()

	if err := r.client.DeleteAddonSecret(ctx, slug, key); err != nil {
		if client.IsAddonNotInstalled(err) {
			tflog.Warn(ctx, "addon already uninstalled, its secrets went with it", map[string]any{"addon_slug": slug, "key": key})
			return
		}
		resp.Diagnostics.AddError("Error Deleting Addon Secret", fmt.Sprintf("Could not delete secret %q of addon %q: %s", key, slug, err))
	}
}

// ImportState takes `<addon_slug>/<key>`. Read then checks that the secret is set.
func (r *AddonSecretResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	slug, key, ok := strings.Cut(req.ID, "/")
	if !ok || slug == "" || key == "" || strings.Contains(key, "/") {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Import an addon secret as <addon_slug>/<key>, for example jira-sync/api_token. Got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("addon_slug"), slug)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), key)...)
}

// addonSecretKeyValidator applies the platform's rule for secret names at plan: 1 to 128 bytes,
// no control characters, no "/", "\" or "..".
type addonSecretKeyValidator struct{}

func (addonSecretKeyValidator) Description(context.Context) string {
	return fmt.Sprintf(`1 to %d bytes, with no control characters, "/", "\" or ".."`, maxAddonSecretKeyLength)
}

func (v addonSecretKeyValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (addonSecretKeyValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	key := req.ConfigValue.ValueString()
	switch {
	case key == "":
		resp.Diagnostics.AddAttributeError(req.Path, "Empty Secret Key", "Set `key` to the name of a secret the addon declares.")
	case len(key) > maxAddonSecretKeyLength:
		resp.Diagnostics.AddAttributeError(req.Path, "Secret Key Too Long",
			fmt.Sprintf("A secret key can be at most %d bytes. This one has %d.", maxAddonSecretKeyLength, len(key)))
	case strings.ContainsAny(key, `/\`) || strings.Contains(key, ".."):
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Secret Key",
			fmt.Sprintf(`A secret key can't contain "/", "\" or "..". Got %q.`, key))
	case strings.ContainsFunc(key, func(c rune) bool { return c < 32 || c == 127 }):
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Secret Key",
			fmt.Sprintf("A secret key can't contain control characters. Got %q.", key))
	}
}
