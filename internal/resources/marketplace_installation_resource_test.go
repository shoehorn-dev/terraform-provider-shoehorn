package resources

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

func TestMarketplaceInstallationResource_Metadata(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.MetadataResponse{}
	r.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "shoehorn"}, resp)

	if resp.TypeName != "shoehorn_marketplace_installation" {
		t.Errorf("TypeName = %q, want %q", resp.TypeName, "shoehorn_marketplace_installation")
	}
}

func TestMarketplaceInstallationResource_Schema_HasRequiredAttributes(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	attrs := resp.Schema.Attributes
	expectedAttrs := []string{
		"id", "slug", "enabled", "config_json", "kind",
		"version", "sync_status", "installed_by", "created_at", "updated_at",
	}
	for _, name := range expectedAttrs {
		if _, ok := attrs[name]; !ok {
			t.Errorf("schema missing attribute %q", name)
		}
	}
}

func TestMarketplaceInstallationResource_Schema_SlugIsRequired(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	attr := resp.Schema.Attributes["slug"]
	if attr == nil {
		t.Fatal("slug attribute not found")
	}
	if !attr.IsRequired() {
		t.Error("slug should be required")
	}
}

func TestMarketplaceInstallationResource_Schema_ConfigJSONIsSensitive(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	attr := resp.Schema.Attributes["config_json"]
	if attr == nil {
		t.Fatal("config_json attribute not found")
	}
	if !attr.IsSensitive() {
		t.Error("config_json should be sensitive")
	}
}

// config_json is the user's to set, and the provider's to keep: a configuration that leaves it out
// plans what the state holds, which Terraform only lets a provider do for a computed attribute.
func TestMarketplaceInstallationResource_Schema_ConfigJSONIsOptionalAndComputed(t *testing.T) {
	r := &MarketplaceInstallationResource{}
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	attr := resp.Schema.Attributes["config_json"]
	if !attr.IsOptional() || !attr.IsComputed() || attr.IsRequired() {
		t.Errorf("config_json: optional %v, computed %v, required %v; want optional and computed", attr.IsOptional(), attr.IsComputed(), attr.IsRequired())
	}
}

// Shoehorn 0.8.0 refuses secret fields in config_json; the description says where they go.
func TestMarketplaceInstallationResource_ConfigJSONPointsAtAddonSecret(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	desc := resp.Schema.Attributes["config_json"].GetDescription()
	if !strings.Contains(desc, "shoehorn_addon_secret") {
		t.Errorf("config_json description should point at shoehorn_addon_secret: %q", desc)
	}
}

func TestMarketplaceInstallationResource_Schema_IDIsComputed(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	attr := resp.Schema.Attributes["id"]
	if attr == nil {
		t.Fatal("id attribute not found")
	}
	if !attr.IsComputed() {
		t.Error("id should be computed")
	}
}

func TestMarketplaceInstallationResource_Configure_WithValidClient(t *testing.T) {
	r := &MarketplaceInstallationResource{}
	c := client.NewClient("https://test.example.com", "key", 30*time.Second)

	resp := &resource.ConfigureResponse{}
	r.Configure(context.Background(), resource.ConfigureRequest{
		ProviderData: c,
	}, resp)

	if resp.Diagnostics.HasError() {
		t.Errorf("unexpected errors: %v", resp.Diagnostics)
	}
	if r.client != c {
		t.Error("client not set correctly")
	}
}

func TestMarketplaceInstallationResource_Configure_WrongType(t *testing.T) {
	r := &MarketplaceInstallationResource{}

	resp := &resource.ConfigureResponse{}
	r.Configure(context.Background(), resource.ConfigureRequest{
		ProviderData: "not a client",
	}, resp)

	if !resp.Diagnostics.HasError() {
		t.Error("expected error for wrong provider data type")
	}
}

func TestMapMarketplaceInstallationToState(t *testing.T) {
	installation := &client.MarketplaceInstallation{
		ID:          "inst-123",
		Slug:        "my-addon",
		Enabled:     true,
		Kind:        "integration",
		Version:     "2.1.0",
		SyncStatus:  "synced",
		InstalledBy: "admin@example.com",
		CreatedAt:   "2025-01-15T10:00:00Z",
		UpdatedAt:   "2025-01-15T11:00:00Z",
	}

	state := &MarketplaceInstallationResourceModel{}
	mapMarketplaceInstallationToState(installation, state)

	if state.ID.ValueString() != "inst-123" {
		t.Errorf("ID = %q, want %q", state.ID.ValueString(), "inst-123")
	}
	if state.Slug.ValueString() != "my-addon" {
		t.Errorf("Slug = %q, want %q", state.Slug.ValueString(), "my-addon")
	}
	if state.Enabled.ValueBool() != true {
		t.Errorf("Enabled = %v, want %v", state.Enabled.ValueBool(), true)
	}
	if state.Kind.ValueString() != "integration" {
		t.Errorf("Kind = %q, want %q", state.Kind.ValueString(), "integration")
	}
	if state.Version.ValueString() != "2.1.0" {
		t.Errorf("Version = %q, want %q", state.Version.ValueString(), "2.1.0")
	}
	if state.SyncStatus.ValueString() != "synced" {
		t.Errorf("SyncStatus = %q, want %q", state.SyncStatus.ValueString(), "synced")
	}
	if state.InstalledBy.ValueString() != "admin@example.com" {
		t.Errorf("InstalledBy = %q, want %q", state.InstalledBy.ValueString(), "admin@example.com")
	}
}

func TestMapMarketplaceInstallationToState_EmptyOptionalFields(t *testing.T) {
	installation := &client.MarketplaceInstallation{
		ID:      "inst-456",
		Slug:    "bare-addon",
		Enabled: false,
	}

	state := &MarketplaceInstallationResourceModel{}
	mapMarketplaceInstallationToState(installation, state)

	if state.ID.ValueString() != "inst-456" {
		t.Errorf("ID = %q, want %q", state.ID.ValueString(), "inst-456")
	}
	if !state.Kind.IsNull() {
		t.Errorf("Kind should be null when empty, got %q", state.Kind.ValueString())
	}
	if !state.Version.IsNull() {
		t.Errorf("Version should be null when empty, got %q", state.Version.ValueString())
	}
	if !state.SyncStatus.IsNull() {
		t.Errorf("SyncStatus should be null when empty, got %q", state.SyncStatus.ValueString())
	}
	if !state.InstalledBy.IsNull() {
		t.Errorf("InstalledBy should be null when empty, got %q", state.InstalledBy.ValueString())
	}
}

func TestMapMarketplaceInstallationToState_ClearsOptionalFields(t *testing.T) {
	state := &MarketplaceInstallationResourceModel{
		Kind:        types.StringValue("old-kind"),
		InstalledBy: types.StringValue("old-user"),
	}

	installation := &client.MarketplaceInstallation{
		ID:      "inst-789",
		Slug:    "cleared-addon",
		Enabled: true,
		// Kind and InstalledBy are empty — cleared
	}

	mapMarketplaceInstallationToState(installation, state)

	if !state.Kind.IsNull() {
		t.Errorf("Kind should be null when API returns empty, got %q", state.Kind.ValueString())
	}
	if !state.InstalledBy.IsNull() {
		t.Errorf("InstalledBy should be null when API returns empty, got %q", state.InstalledBy.ValueString())
	}
}

// From Shoehorn 0.8.0 the installation says whether the addon runs and how its last sync failed.
func TestMarketplaceInstallationResource_Schema_HasStatusAttributes(t *testing.T) {
	r := NewMarketplaceInstallationResource()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)

	for _, name := range []string{"addon_status", "last_sync_reason"} {
		attr, ok := resp.Schema.Attributes[name]
		if !ok {
			t.Errorf("schema missing attribute %q", name)
			continue
		}
		if !attr.IsComputed() || attr.IsRequired() || attr.IsOptional() {
			t.Errorf("%s should be computed only", name)
		}
		if attr.GetDescription() == "" {
			t.Errorf("%s has no description", name)
		}
	}
}

func TestMapMarketplaceInstallationToState_Status(t *testing.T) {
	state := &MarketplaceInstallationResourceModel{
		AddonStatus:    types.StringValue("running"),
		LastSyncReason: types.StringValue("threw"),
	}
	mapMarketplaceInstallationToState(&client.MarketplaceInstallation{
		ID: "inst-1", Slug: "jira-sync", Enabled: true, AddonStatus: "switched_off", LastSyncReason: "timed_out",
	}, state)
	if state.AddonStatus.ValueString() != "switched_off" || state.LastSyncReason.ValueString() != "timed_out" {
		t.Errorf("addon_status %q, last_sync_reason %q; want switched_off and timed_out", state.AddonStatus.ValueString(), state.LastSyncReason.ValueString())
	}

	// A widget, an older Shoehorn, or a sync that went fine: nothing to say.
	mapMarketplaceInstallationToState(&client.MarketplaceInstallation{ID: "inst-1", Slug: "jira-sync", Enabled: true}, state)
	if !state.AddonStatus.IsNull() || !state.LastSyncReason.IsNull() {
		t.Errorf("addon_status %v and last_sync_reason %v should be null when the API says nothing", state.AddonStatus, state.LastSyncReason)
	}
}

// An addon that is installed but didn't load is a warning, with the reason when the API gives one:
// the apply did what was asked, and the addon still doesn't run.
func TestAddonLoadWarning(t *testing.T) {
	for name, tc := range map[string]struct {
		installation client.MarketplaceInstallation
		warns        bool
		wantInDetail []string
	}{
		"the install answer says why": {
			client.MarketplaceInstallation{Slug: "jira-sync", LoadError: "SyntaxError: unexpected token in addon.js:41"},
			true, []string{`"jira-sync"`, "SyntaxError: unexpected token in addon.js:41", "shoehorn addon status jira-sync"},
		},
		"the stored status is error, with the last error": {
			client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "error", LastError: "This addon needs Shoehorn 0.9.0 or later. This is 0.8.0."},
			true, []string{"This addon needs Shoehorn 0.9.0 or later. This is 0.8.0."},
		},
		"the stored status is error and the reason isn't shown to this key": {
			client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "error"},
			true, []string{`"jira-sync"`, "shoehorn addon status jira-sync"},
		},
		"running":      {client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "running"}, false, nil},
		"stopped":      {client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "stopped"}, false, nil},
		"switched off": {client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "switched_off"}, false, nil},
		"a last error on an addon that runs": {
			client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "running", LastError: "Jira answered 401"}, false, nil,
		},
		"an older Shoehorn": {client.MarketplaceInstallation{Slug: "jira-sync"}, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			summary, detail, warns := addonLoadWarning(&tc.installation)
			if warns != tc.warns {
				t.Fatalf("warns = %v, want %v (%q)", warns, tc.warns, detail)
			}
			if !warns {
				if summary != "" || detail != "" {
					t.Errorf("no warning, but summary %q and detail %q", summary, detail)
				}
				return
			}
			if summary == "" {
				t.Error("a warning needs a summary")
			}
			for _, want := range tc.wantInDetail {
				if !strings.Contains(detail, want) {
					t.Errorf("detail %q, want %q in it", detail, want)
				}
			}
			if strings.Contains(detail, ": .") || strings.Contains(detail, ":  ") {
				t.Errorf("detail %q has an empty reason in it", detail)
			}
		})
	}
}

// The warning reaches the apply's diagnostics: from the answer at hand, or from the install that
// came before a config save, whose answer has no slug in it.
func TestWarnWhenNotLoaded(t *testing.T) {
	var diags diag.Diagnostics
	warnWhenNotLoaded(&diags, "jira-sync", &client.MarketplaceInstallation{Slug: "jira-sync", AddonStatus: "running"}, "")
	if len(diags) != 0 {
		t.Fatalf("a running addon gave %v", diags)
	}

	warnWhenNotLoaded(&diags, "jira-sync", &client.MarketplaceInstallation{}, "SyntaxError in addon.js:41")
	if diags.WarningsCount() != 1 || diags.HasError() {
		t.Fatalf("diagnostics = %v, want one warning and no error", diags)
	}
	detail := diags[0].Detail()
	for _, want := range []string{`"jira-sync"`, "SyntaxError in addon.js:41", "shoehorn addon status jira-sync"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail %q, want %q in it", detail, want)
		}
	}

	// The newer answer wins over the earlier one.
	diags = nil
	warnWhenNotLoaded(&diags, "jira-sync", &client.MarketplaceInstallation{LoadError: "config: base_url is required"}, "SyntaxError in addon.js:41")
	if diags.WarningsCount() != 1 || !strings.Contains(diags[0].Detail(), "base_url is required") || strings.Contains(diags[0].Detail(), "SyntaxError") {
		t.Errorf("diagnostics = %v, want the config save's reason only", diags)
	}
}
