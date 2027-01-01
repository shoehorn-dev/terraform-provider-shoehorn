package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

var (
	_ resource.Resource                = &MarketplaceInstallationResource{}
	_ resource.ResourceWithImportState = &MarketplaceInstallationResource{}
	_ resource.ResourceWithModifyPlan  = &MarketplaceInstallationResource{}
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
		Description: "Manages a Shoehorn marketplace item installation. An installed addon can do what its manifest asks for. Destroying it uninstalls the item. " +
			"From Shoehorn 0.8.0, uninstalling an addon also deletes its secrets and the catalog entities and documents it wrote. " +
			"Needs an API key with the `marketplace:write` scope.",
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
					"from Shoehorn 0.8.0 they are refused here. Set each one with `shoehorn_addon_secret`. " +
					"Terraform compares it with what Shoehorn stores as JSON: key order and spacing don't matter, " +
					"and a change made outside Terraform shows in the next plan. " +
					"Without `config_json`, Terraform leaves the addon's settings as they are. " +
					"Everyone who manages addons can read these settings. " +
					"Before Shoehorn 0.8.0, everyone who can see the marketplace can.",
				Optional: true,
				// Computed, for the one thing the provider decides: a configuration that leaves
				// config_json out plans what the state holds.
				Computed:      true,
				Sensitive:     true,
				Validators:    []validator.String{configJSONValidator{}},
				PlanModifiers: []planmodifier.String{configJSONSameAsState{}},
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
				Description: "How an addon's last sync failed: threw, timed_out, crashed or reported, or, when it wasn't the addon's doing, lost, no_room or internal. Null when it was ok or nothing has synced. From Shoehorn 0.8.0.",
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
	if isAlreadyInstalled(err) {
		// Installed outside Terraform, or by an apply whose answer was lost. Terraform doesn't
		// take over what it didn't make: the way in is an import.
		resp.Diagnostics.AddError("Marketplace Item Already Installed", fmt.Sprintf(
			"Marketplace item %q is already installed, and it isn't in the Terraform state. "+
				"That happens when it was installed outside Terraform, or when an earlier apply installed it and never got the answer. "+
				"The first `shoehorn addon publish` of an addon installs it too. "+
				"Bring it into the state, then apply again:\n\n  terraform import shoehorn_marketplace_installation.NAME %s\n\n"+
				"NAME is this resource's name in your configuration. An import block with the same id does the same.", slug, slug))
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

	// Only the read after an import has no id yet: an import puts the slug in the state and
	// nothing else.
	afterImport := state.ID.IsNull()
	mapMarketplaceInstallationToState(installation, &state)
	state.ConfigJSON = configAfterRead(state.ConfigJSON, installation.Config, afterImport)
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
	// With its numbers as written: what is saved is what the configuration says, digit for digit.
	value, err := decodeJSON(text)
	config, isObject := value.(map[string]interface{})
	if err != nil || !isObject {
		return nil, "config_json has to be a JSON object, such as jsonencode({ base_url = \"https://example.com\" }). " +
			"This value isn't one: it isn't valid JSON, or it is a list, a text, a number or null."
	}
	// Kept as written, a number has to be checked here: one that can't be saved would fail the
	// apply after the install.
	if holdsNumberOutOfRange(config) {
		return nil, fmt.Sprintf("config_json holds a number that is out of range: it is too large, or it has more than %d digits after the decimal point.", maxDecimalPlaces)
	}
	return config, ""
}

// maxDecimalPlaces is how many digits after the decimal point Shoehorn's database keeps in a
// number of an addon's settings (a Postgres numeric), counted as the number is written.
const maxDecimalPlaces = 16383

// holdsNumberOutOfRange reports whether a decoded JSON value holds a number that numberFits
// refuses.
func holdsNumberOutOfRange(value interface{}) bool {
	switch v := value.(type) {
	case map[string]interface{}:
		for _, item := range v {
			if holdsNumberOutOfRange(item) {
				return true
			}
		}
	case []interface{}:
		return slices.ContainsFunc(v, holdsNumberOutOfRange)
	case json.Number:
		return !numberFits(string(v))
	}
	return false
}

// numberFits reports whether a number of config_json can be saved as it is written.
//
// It may be no larger than a float64 can be: config_json never took a larger one, when it was
// read as a float. The database's own limit is further out, at 131072 digits. And it may have no
// more digits after the decimal point than the database keeps. Sent as a rounded float such a
// number was saved; as written it would be refused, after the install.
func numberFits(text string) bool {
	if _, err := json.Number(text).Float64(); err != nil {
		return false
	}
	mantissa, power, hasPower := strings.Cut(strings.ToLower(text), "e")
	exponent := 0
	if hasPower {
		var err error
		// Bounded on both sides before anything is calculated with it: at the smallest integer
		// the count of decimal places below would wrap round.
		if exponent, err = strconv.Atoi(power); err != nil || exponent > maxComparedExponent || exponent < -maxComparedExponent {
			return false
		}
	}
	_, fraction, _ := strings.Cut(mantissa, ".")
	return len(fraction)-exponent <= maxDecimalPlaces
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

	// config_json isn't taken from here. Create and Update keep what the plan says, and Read
	// compares it with Shoehorn's copy (configAfterRead).
}

// configAfterRead is config_json after a read: what the state held, compared with the settings
// Shoehorn stores (SDK-095).
//
// The same settings keep the text the user wrote: Shoehorn's copy can be ordered and spaced
// differently, and taking it would show a change at every plan. Other settings are taken as
// Shoehorn has them, so the plan shows the change back to the configuration's.
//
// stored is nil when Shoehorn didn't say: it leaves the settings out for a key that may read
// addons and not manage them. Nothing can be compared then. A resource without config_json stays
// without, except after an import, where the stored settings are what the first plan compares the
// configuration with.
func configAfterRead(held types.String, stored map[string]interface{}, afterImport bool) types.String {
	if stored == nil {
		return held
	}
	// One line of JSON with the keys in order. A map that was decoded from JSON encodes again; if
	// it ever didn't, there would be nothing to compare with either.
	encoded, err := json.Marshal(stored)
	if err != nil {
		return held
	}
	theirs := string(encoded)
	if held.IsNull() {
		// Empty settings are taken as empty settings: a configuration that says {} then plans
		// nothing.
		if afterImport {
			return types.StringValue(theirs)
		}
		return held
	}
	if sameJSON(held.ValueString(), theirs) {
		return held
	}
	return types.StringValue(theirs)
}

// sameJSON reports whether two texts are the same JSON value. A text that isn't JSON is the same
// as nothing. Numbers are compared by value, with every digit: 25 is 25.0, and two ids of 19
// digits that differ in the last one are two ids.
func sameJSON(a, b string) bool {
	left, err := decodeJSON(a)
	if err != nil {
		return false
	}
	right, err := decodeJSON(b)
	if err != nil {
		return false
	}
	return sameValue(left, right)
}

// decodeJSON reads one JSON value and keeps its numbers as written. Decoded the usual way a
// number becomes a float64, which rounds a long one: a whole number past 9007199254740992, which
// has 16 digits, and a long fraction.
func decodeJSON(text string) (interface{}, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value interface{}
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("text after the JSON value")
	}
	return value, nil
}

func sameValue(a, b interface{}) bool {
	switch left := a.(type) {
	case map[string]interface{}:
		right, ok := b.(map[string]interface{})
		if !ok || len(left) != len(right) {
			return false
		}
		for key, value := range left {
			other, has := right[key]
			if !has || !sameValue(value, other) {
				return false
			}
		}
		return true
	case []interface{}:
		right, ok := b.([]interface{})
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !sameValue(left[i], right[i]) {
				return false
			}
		}
		return true
	case json.Number:
		right, ok := b.(json.Number)
		return ok && sameNumber(left, right)
	default: // a text, true, false or null
		return a == b
	}
}

// sameNumber compares two JSON numbers by value, without turning either into a float or writing
// out a power of ten: each becomes its digits and one exponent.
func sameNumber(a, b json.Number) bool {
	left, leftOK := decimalOf(string(a))
	right, rightOK := decimalOf(string(b))
	if !leftOK || !rightOK {
		return a == b
	}
	return left == right
}

// decimal is a number as digits times a power of ten, with no zero to spare at either end, so
// 25, 25.0 and 2.5e1 are all {digits: "25"}. Zero is {digits: "0"}, whatever its sign.
type decimal struct {
	negative bool
	digits   string
	exponent int
}

// maxComparedExponent bounds the powers of ten that are compared by value, and that config_json
// may hold. Past it only the same text is the same number. No database stores a number that large
// or that small. Every calculation with a power comes after this bound, on both sides, which is
// what keeps it inside an int.
const maxComparedExponent = 1_000_000

// decimalOf reads a JSON number. Not ok for a power of ten past maxComparedExponent.
func decimalOf(text string) (decimal, bool) {
	var d decimal
	text, d.negative = strings.CutPrefix(text, "-")
	mantissa, power, hasPower := strings.Cut(strings.ToLower(text), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	d.digits = strings.TrimRight(digits, "0")
	if d.digits == "" {
		// Zero, whatever its sign and its power.
		return decimal{digits: "0"}, true
	}
	if hasPower {
		exponent, err := strconv.Atoi(power)
		if err != nil || exponent > maxComparedExponent || exponent < -maxComparedExponent {
			return decimal{}, false
		}
		d.exponent = exponent
	}
	d.exponent += len(digits) - len(d.digits) - len(fraction)
	return d, true
}

// ModifyPlan plans nothing where nothing the configuration sets differs from the state.
//
// The framework marks every read-only attribute "known after apply" as soon as the
// configuration's text differs from the state's, before config_json's modifier finds that both
// say the same. Left like that, an imported installation with the same settings would plan an
// update that changes nothing.
func (r *MarketplaceInstallationResource) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return // a create or a destroy
	}
	var planned, held, configured map[string]tftypes.Value
	if err := req.Plan.Raw.As(&planned); err != nil {
		resp.Diagnostics.AddError("Error Planning Marketplace Installation", "Could not read the plan: "+err.Error())
		return
	}
	if err := req.State.Raw.As(&held); err != nil {
		resp.Diagnostics.AddError("Error Planning Marketplace Installation", "Could not read the state: "+err.Error())
		return
	}
	if err := req.Config.Raw.As(&configured); err != nil {
		resp.Diagnostics.AddError("Error Planning Marketplace Installation", "Could not read the configuration: "+err.Error())
		return
	}
	for name, value := range planned {
		if value.Equal(held[name]) {
			continue
		}
		// "Known after apply" on an attribute the configuration leaves out is the framework's
		// mark. On one the configuration sets, it is a value still to come, and a change.
		if !value.IsKnown() && configured[name].IsNull() {
			continue
		}
		return
	}
	resp.Plan.Raw = req.State.Raw
}

// configJSONSameAsState plans no change for a config_json that says the same as the state's. The
// state's text is kept, so that an imported installation, or a jsonencode that was reformatted,
// saves nothing and doesn't load the addon again. With nothing else to change, ModifyPlan then
// makes the plan the state.
//
// A configuration that leaves config_json out leaves the settings alone: an apply never sends
// "no settings". The plan keeps what the state holds, which is nothing for an installation
// Terraform made without settings, and the stored settings after an import. Planned as null,
// those showed as a change to null that the apply didn't make.
type configJSONSameAsState struct{}

func (configJSONSameAsState) Description(context.Context) string {
	return "The same JSON as the state's plans no change, and so does leaving it out."
}

func (m configJSONSameAsState) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (configJSONSameAsState) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
		return
	}
	// A value that is not known yet has no text, and no text is the same as nothing.
	if sameJSON(req.ConfigValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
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

// isAlreadyInstalled tells the 409 of an item that is installed from the others: a retired item
// (ITEM_RETIRED) and addons that are turned off (ADDONS_OFF) can't be imported either.
func isAlreadyInstalled(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && (apiErr.Code == "CONFLICT" || apiErr.Code == "")
}
