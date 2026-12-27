package resources

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

var (
	_ resource.Resource                = &MarketplaceInstallationResource{}
	_ resource.ResourceWithImportState = &MarketplaceInstallationResource{}
)

// MarketplaceInstallationResource defines the resource implementation.
type MarketplaceInstallationResource struct {
	client *client.Client
}

// MarketplaceInstallationResourceModel describes the resource data model.
type MarketplaceInstallationResourceModel struct {
	ID          types.String `tfsdk:"id"`
	Slug        types.String `tfsdk:"slug"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	ConfigJSON  types.String `tfsdk:"config_json"`
	Kind        types.String `tfsdk:"kind"`
	Version     types.String `tfsdk:"version"`
	SyncStatus  types.String `tfsdk:"sync_status"`
	AddonStatus types.String `tfsdk:"addon_status"`
	// LastSyncReason is how the addon's last sync failed.
	LastSyncReason types.String `tfsdk:"last_sync_reason"`
	InstalledBy    types.String `tfsdk:"installed_by"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

// NewMarketplaceInstallationResource creates a new marketplace installation resource.
func NewMarketplaceInstallationResource() resource.Resource {
	return &MarketplaceInstallationResource{}
}

func (r *MarketplaceInstallationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_marketplace_installation"
}

func (r *MarketplaceInstallationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Shoehorn marketplace item installation. Destroying it uninstalls the item. " +
			"From Shoehorn 0.8.0, uninstalling an addon also deletes its secrets and the catalog entities it wrote.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The unique identifier of the installation.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"slug": schema.StringAttribute{
				Description: "The marketplace item slug. Changing this requires uninstall/reinstall.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the marketplace item is enabled.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"config_json": schema.StringAttribute{
				Description: "The addon configuration as a JSON string. Leave out the addon's secret fields: " +
					"from Shoehorn 0.8.0 they are refused here. Set each one with `shoehorn_addon_secret`.",
				Optional:   true,
				Sensitive:  true,
				Validators: []validator.String{configJSONValidator{}},
			},
			"kind": schema.StringAttribute{
				Description: "The marketplace item kind.",
				Computed:    true,
			},
			"version": schema.StringAttribute{
				Description: "The installed version.",
				Computed:    true,
			},
			"sync_status": schema.StringAttribute{
				Description: "The synchronization status.",
				Computed:    true,
			},
			"addon_status": schema.StringAttribute{
				Description: "Whether an addon runs: running, error (its newest version or its settings didn't load), stopped, switched_off (its scheduled syncs kept crashing) or loading. Null for a widget or template, and on Shoehorn before 0.8.0.",
				Computed:    true,
			},
			"last_sync_reason": schema.StringAttribute{
				Description: "How an addon's last sync failed: threw, timed_out, crashed or reported. Null when it was ok or nothing has synced. From Shoehorn 0.8.0.",
				Computed:    true,
			},
			"installed_by": schema.StringAttribute{
				Description: "The user who installed the item.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description: "The creation timestamp.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"updated_at": schema.StringAttribute{
				Description: "The last update timestamp.",
				Computed:    true,
			},
		},
	}
}

func (r *MarketplaceInstallationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *MarketplaceInstallationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Debug(ctx, "creating marketplace installation")

	var plan MarketplaceInstallationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	slug := plan.Slug.ValueString()
	// What the plan asks for, read before the state below is written from Shoehorn's answers:
	// mapping an answer onto the plan replaces enabled with what the install made it.
	disable := !plan.Enabled.IsNull() && !plan.Enabled.IsUnknown() && !plan.Enabled.ValueBool()
	withConfig := !plan.ConfigJSON.IsNull() && !plan.ConfigJSON.IsUnknown()

	// Read before anything is installed. A config that can't be sent used to fail the apply after
	// the install, which left a tainted resource: the next apply uninstalled the addon, with its
	// secrets and its entities, and installed it again.
	var configMap map[string]interface{}
	if withConfig {
		var problem string
		if configMap, problem = configObject(plan.ConfigJSON.ValueString()); problem != "" {
			resp.Diagnostics.AddAttributeError(path.Root("config_json"), "Invalid Config JSON", problem)
			return
		}
	}

	// Install the marketplace item
	installation, err := r.client.InstallMarketplaceItem(ctx, slug)
	if client.IsAlreadyExists(err) {
		// Installed outside Terraform, or by an apply whose answer was lost. Terraform doesn't
		// take over what it didn't make: the way in is an import.
		resp.Diagnostics.AddError("Marketplace Item Already Installed", fmt.Sprintf(
			"Marketplace item %q is already installed, and it isn't in the Terraform state. "+
				"That happens when it was installed outside Terraform, or when an earlier apply installed it and never got the answer. "+
				"Bring it into the state, then apply again:\n\n  terraform import shoehorn_marketplace_installation.NAME %s\n\n"+
				"NAME is this resource's name in your configuration.", slug, slug))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Installing Marketplace Item", fmt.Sprintf("Could not install marketplace item %q: %s", slug, err))
		return
	}

	// Why the addon doesn't run, from the newest answer that says.
	notLoaded := installation.LoadError

	// Save partial state so Terraform tracks the resource even if subsequent steps fail
	mapMarketplaceInstallationToState(installation, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// If enabled is false, disable the item after install
	if disable {
		tflog.Debug(ctx, "disabling marketplace item after install", map[string]any{"slug": slug})
		if err := r.client.DisableMarketplaceItem(ctx, slug); err != nil {
			resp.Diagnostics.AddError("Error Disabling Marketplace Item", fmt.Sprintf("Could not disable marketplace item %q: %s", slug, err))
			return
		}
		// A disabled addon is asked not to run.
		notLoaded = ""
	}

	// If config_json is set, update the config
	if withConfig {
		tflog.Debug(ctx, "updating marketplace item config", map[string]any{"slug": slug})
		load, err := r.client.UpdateMarketplaceItemConfig(ctx, slug, configMap)
		if err != nil {
			resp.Diagnostics.AddError("Error Updating Marketplace Item Config", fmt.Sprintf("Could not update config for marketplace item %q: %s", slug, err))
			return
		}
		// An addon that needs its settings fails to load at install and loads now. Nothing loads
		// while it is disabled, and the answer then has no reason.
		notLoaded = load.LoadError
	}

	// Neither a disable nor a config save answers with the installation, so it is read, as an
	// update reads it. The install's own answer is the installation.
	if disable || withConfig {
		installation, err = r.client.GetMarketplaceInstallation(ctx, slug)
		if err != nil {
			resp.Diagnostics.AddError("Error Reading Marketplace Installation", fmt.Sprintf("Could not read marketplace installation %q after creating it: %s", slug, err))
			return
		}
	}

	// config_json stays what the plan says: Shoehorn's copy can be formatted differently.
	mapMarketplaceInstallationToState(installation, &plan)
	warnWhenNotLoaded(&resp.Diagnostics, slug, installation, notLoaded)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *MarketplaceInstallationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Debug(ctx, "reading marketplace installation")

	var state MarketplaceInstallationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	slug := state.Slug.ValueString()
	installation, err := r.client.GetMarketplaceInstallation(ctx, slug)
	if err != nil {
		if client.IsNotFound(err) {
			tflog.Warn(ctx, "marketplace installation not found, removing from state", map[string]any{"slug": slug})
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Marketplace Installation", fmt.Sprintf("Could not read marketplace installation %q: %s", slug, err))
		return
	}

	mapMarketplaceInstallationToState(installation, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *MarketplaceInstallationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Debug(ctx, "updating marketplace installation")

	var plan MarketplaceInstallationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state MarketplaceInstallationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	slug := plan.Slug.ValueString()

	// Read before anything changes, as in Create: a config that can't be sent changes nothing.
	configChanged := !plan.ConfigJSON.Equal(state.ConfigJSON) && !plan.ConfigJSON.IsNull() && !plan.ConfigJSON.IsUnknown()
	var configMap map[string]interface{}
	if configChanged {
		var problem string
		if configMap, problem = configObject(plan.ConfigJSON.ValueString()); problem != "" {
			resp.Diagnostics.AddAttributeError(path.Root("config_json"), "Invalid Config JSON", problem)
			return
		}
	}

	// Toggle enabled/disabled if changed
	planEnabled := plan.Enabled.ValueBool()
	stateEnabled := state.Enabled.ValueBool()
	if planEnabled != stateEnabled {
		tflog.Debug(ctx, "toggling marketplace item enabled state", map[string]any{"slug": slug, "enabled": planEnabled})
		if planEnabled {
			if err := r.client.EnableMarketplaceItem(ctx, slug); err != nil {
				resp.Diagnostics.AddError("Error Enabling Marketplace Item", fmt.Sprintf("Could not enable marketplace item %q: %s", slug, err))
				return
			}
		} else {
			if err := r.client.DisableMarketplaceItem(ctx, slug); err != nil {
				resp.Diagnostics.AddError("Error Disabling Marketplace Item", fmt.Sprintf("Could not disable marketplace item %q: %s", slug, err))
				return
			}
		}
	}

	// Update config if changed
	if configChanged {
		if _, err := r.client.UpdateMarketplaceItemConfig(ctx, slug, configMap); err != nil {
			resp.Diagnostics.AddError("Error Updating Marketplace Item Config", fmt.Sprintf("Could not update config for marketplace item %q: %s", slug, err))
			return
		}
	}

	// Re-read the installation to get the latest state
	installation, err := r.client.GetMarketplaceInstallation(ctx, slug)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Marketplace Installation", fmt.Sprintf("Could not read marketplace installation %q after update: %s", slug, err))
		return
	}

	mapMarketplaceInstallationToState(installation, &plan)
	warnWhenNotLoaded(&resp.Diagnostics, slug, installation, "")
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *MarketplaceInstallationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Debug(ctx, "deleting marketplace installation")

	var state MarketplaceInstallationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	slug := state.Slug.ValueString()
	if err := r.client.UninstallMarketplaceItem(ctx, slug); err != nil {
		if client.IsNotFound(err) {
			tflog.Warn(ctx, "marketplace installation already removed, removing from state", map[string]any{"slug": slug})
			return
		}
		resp.Diagnostics.AddError("Error Uninstalling Marketplace Item", fmt.Sprintf("Could not uninstall marketplace item %q: %s", slug, err))
		return
	}
}

func (r *MarketplaceInstallationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("slug"), req, resp)
}

// configObject reads config_json as the JSON object Shoehorn takes. The problem it returns never
// repeats the value, which is sensitive: a decoder's own error quotes the text around the fault.
func configObject(text string) (config map[string]interface{}, problem string) {
	if err := json.Unmarshal([]byte(text), &config); err != nil || config == nil {
		return nil, "config_json has to be a JSON object, such as jsonencode({ base_url = \"https://example.com\" }). " +
			"This value isn't one: it isn't valid JSON, or it is a list, a text, a number or null."
	}
	return config, ""
}

// configJSONValidator refuses a config_json that isn't a JSON object at plan, before any apply
// has installed something for it.
type configJSONValidator struct{}

func (configJSONValidator) Description(context.Context) string { return "a JSON object" }

func (v configJSONValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (configJSONValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, problem := configObject(req.ConfigValue.ValueString()); problem != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Config JSON", problem)
	}
}

func mapMarketplaceInstallationToState(installation *client.MarketplaceInstallation, state *MarketplaceInstallationResourceModel) {
	state.ID = types.StringValue(installation.ID)
	state.Slug = types.StringValue(installation.Slug)
	state.Enabled = types.BoolValue(installation.Enabled)
	state.Kind = stringValueOrNull(installation.Kind)
	state.Version = stringValueOrNull(installation.Version)
	state.SyncStatus = stringValueOrNull(installation.SyncStatus)
	state.AddonStatus = stringValueOrNull(installation.AddonStatus)
	state.LastSyncReason = stringValueOrNull(installation.LastSyncReason)
	state.InstalledBy = stringValueOrNull(installation.InstalledBy)
	state.CreatedAt = stringValueOrNull(installation.CreatedAt)
	state.UpdatedAt = stringValueOrNull(installation.UpdatedAt)

	// Don't overwrite config_json from API -- preserve user's original JSON to avoid format diffs.
	// config_json is only written during Create/Update from the plan value.
}

// addonLoadWarning says when an installed addon doesn't run because it didn't load, and why when
// the API tells this key. The apply did what was asked, so it is a warning and not an error.
func addonLoadWarning(installation *client.MarketplaceInstallation) (summary, detail string, warns bool) {
	if installation.LoadError == "" && installation.AddonStatus != "error" {
		return "", "", false
	}
	reason := installation.LoadError
	if reason == "" {
		reason = installation.LastError
	}
	detail = fmt.Sprintf("The addon %q is installed and its settings are saved, but it didn't load", installation.Slug)
	if reason != "" {
		detail += ": " + reason
	}
	detail += fmt.Sprintf(". See its status with: shoehorn addon status %s", installation.Slug)
	return "Addon installed but not running", detail, true
}

// warnWhenNotLoaded adds the warning of addonLoadWarning. earlier is a load error from an answer
// before the one in installation, such as the install that came before a config save.
func warnWhenNotLoaded(diags *diag.Diagnostics, slug string, installation *client.MarketplaceInstallation, earlier string) {
	checked := *installation
	if checked.Slug == "" {
		checked.Slug = slug
	}
	if checked.LoadError == "" {
		checked.LoadError = earlier
	}
	if summary, detail, warns := addonLoadWarning(&checked); warns {
		diags.AddWarning(summary, detail)
	}
}
