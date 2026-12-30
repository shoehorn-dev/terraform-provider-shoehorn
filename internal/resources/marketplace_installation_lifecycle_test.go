package resources

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Read, Update, Delete and import of an installation against the fake Shoehorn the create tests
// use. They had no test, and Update only one of its refusal (the test-quality review, QA-6).

// storedInstallation is an installation as Terraform holds it after an apply.
func storedInstallation(enabled bool, configJSON string) MarketplaceInstallationResourceModel {
	m := installationWith(enabled, configJSON)
	m.ID, m.Kind, m.Version, m.SyncStatus = types.StringValue("inst-001"), types.StringValue("addon"), types.StringValue("1.2.0"), types.StringValue("pending")
	m.AddonStatus, m.LastSyncReason = types.StringValue("running"), types.StringNull()
	m.InstalledBy, m.CreatedAt, m.UpdatedAt = types.StringValue("ci@example.com"), types.StringValue("2026-12-27T04:00:00Z"), types.StringValue("2026-12-27T04:00:01Z")
	return m
}

func modelOf(t *testing.T, state tfsdk.State) MarketplaceInstallationResourceModel {
	t.Helper()
	var m MarketplaceInstallationResourceModel
	if diags := state.Get(context.Background(), &m); diags.HasError() {
		t.Fatal(diags)
	}
	return m
}

func readInstallation(t *testing.T, f *fakeMarketplace, held MarketplaceInstallationResourceModel) *resource.ReadResponse {
	t.Helper()
	r := &MarketplaceInstallationResource{client: f.client(t)}
	state := stateOf(t, r, &held)
	resp := &resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
	return resp
}

func updateInstallation(t *testing.T, f *fakeMarketplace, before, after MarketplaceInstallationResourceModel) (*resource.UpdateResponse, MarketplaceInstallationResourceModel) {
	t.Helper()
	r := &MarketplaceInstallationResource{client: f.client(t)}
	state := stateOf(t, r, &before)
	plan := tfsdk.Plan{Schema: schemaOf(t, r)}
	if diags := plan.Set(context.Background(), &after); diags.HasError() {
		t.Fatal(diags)
	}
	resp := &resource.UpdateResponse{State: state}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: state}, resp)
	return resp, modelOf(t, resp.State)
}

func deleteInstallation(t *testing.T, f *fakeMarketplace) *resource.DeleteResponse {
	t.Helper()
	r := &MarketplaceInstallationResource{client: f.client(t)}
	held := storedInstallation(true, "")
	state := stateOf(t, r, &held)
	resp := &resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, resp)
	return resp
}

func calls(f *fakeMarketplace) string { return strings.Join(f.calls, ", ") }

// A read takes what Shoehorn says, and leaves config_json as the user wrote it: Shoehorn's copy
// can be formatted differently, and a refresh that took it would show a change at every plan.
func TestMarketplaceInstallationResource_ReadTakesWhatShoehornSays(t *testing.T) {
	f := &fakeMarketplace{enabled: false} // someone disabled it outside Terraform

	resp := readInstallation(t, f, storedInstallation(true, `{ "base_url": "https://example.atlassian.net" }`))

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	got := modelOf(t, resp.State)
	if got.Enabled.ValueBool() || got.AddonStatus.ValueString() != "stopped" || got.ID.ValueString() != "inst-001" {
		t.Errorf("state after the read: enabled %v, addon_status %q, id %q; want what Shoehorn holds", got.Enabled, got.AddonStatus, got.ID)
	}
	if got.ConfigJSON.ValueString() != `{ "base_url": "https://example.atlassian.net" }` {
		t.Errorf("config_json after the read = %q, want it as it was written", got.ConfigJSON.ValueString())
	}
}

// Only "not installed" takes the resource out of the state. Any other failure of the read keeps
// it: dropping it for a 500 would make the next plan install an addon that is there, and that
// apply would end in "already installed".
func TestMarketplaceInstallationResource_ReadDropsTheResourceOnlyWhenItIsGone(t *testing.T) {
	gone := readInstallation(t, &fakeMarketplace{readStatus: http.StatusNotFound}, storedInstallation(true, ""))
	if gone.Diagnostics.HasError() || !gone.State.Raw.IsNull() {
		t.Errorf("a 404: diagnostics %v, state removed %v; want no error and the resource gone", gone.Diagnostics, gone.State.Raw.IsNull())
	}

	for _, status := range []int{http.StatusInternalServerError, http.StatusForbidden} {
		failed := readInstallation(t, &fakeMarketplace{readStatus: status}, storedInstallation(true, ""))
		if !strings.Contains(diagText(failed.Diagnostics.Errors()), "Error Reading Marketplace Installation") {
			t.Errorf("a %d: diagnostics %v, want the read's error", status, failed.Diagnostics)
		}
		if failed.State.Raw.IsNull() {
			t.Errorf("a %d took the resource out of the state", status)
		}
	}
}

func TestMarketplaceInstallationResource_UpdateDisablesAndEnables(t *testing.T) {
	off := &fakeMarketplace{enabled: true, storedStatus: "running"}
	resp, got := updateInstallation(t, off, storedInstallation(true, ""), storedInstallation(false, ""))
	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 0 {
		t.Fatalf("disable: diagnostics %v", resp.Diagnostics)
	}
	if want := "POST /api/v1/marketplace/jira-sync/disable, GET /api/v1/marketplace/installed/jira-sync"; calls(off) != want {
		t.Errorf("disable made the calls %q, want %q", calls(off), want)
	}
	if got.Enabled.ValueBool() || got.AddonStatus.ValueString() != "stopped" {
		t.Errorf("state after the disable: enabled %v, addon_status %q", got.Enabled, got.AddonStatus)
	}

	on := &fakeMarketplace{enabled: false, storedStatus: "running"}
	resp, got = updateInstallation(t, on, storedInstallation(false, ""), storedInstallation(true, ""))
	if resp.Diagnostics.HasError() {
		t.Fatalf("enable: diagnostics %v", resp.Diagnostics)
	}
	if want := "POST /api/v1/marketplace/jira-sync/enable, GET /api/v1/marketplace/installed/jira-sync"; calls(on) != want {
		t.Errorf("enable made the calls %q, want %q", calls(on), want)
	}
	if !got.Enabled.ValueBool() || got.AddonStatus.ValueString() != "running" {
		t.Errorf("state after the enable: enabled %v, addon_status %q", got.Enabled, got.AddonStatus)
	}
}

func TestMarketplaceInstallationResource_UpdateSavesAChangedConfig(t *testing.T) {
	f := &fakeMarketplace{enabled: true, configBody: `{"loaded":true}`, storedStatus: "running"}

	resp, got := updateInstallation(t, f, storedInstallation(true, `{"base_url":"https://old.example.com"}`),
		storedInstallation(true, `{"base_url":"https://new.example.com","page":50}`))

	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 0 {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if want := "PUT /api/v1/marketplace/jira-sync/config, GET /api/v1/marketplace/installed/jira-sync"; calls(f) != want {
		t.Errorf("calls %q, want %q: the config is saved, and nothing is switched", calls(f), want)
	}
	if f.config["base_url"] != "https://new.example.com" || f.config["page"] != json.Number("50") {
		t.Errorf("Shoehorn got the config %v", f.config)
	}
	if got.ConfigJSON.ValueString() != `{"base_url":"https://new.example.com","page":50}` {
		t.Errorf("config_json in the state = %q, want the plan's", got.ConfigJSON.ValueString())
	}
}

// A config that didn't change isn't sent again: saving it reloads the addon.
func TestMarketplaceInstallationResource_UpdateLeavesAnUnchangedConfigAlone(t *testing.T) {
	f := &fakeMarketplace{enabled: true, storedStatus: "running"}
	same := `{"base_url":"https://example.com"}`

	resp, _ := updateInstallation(t, f, storedInstallation(true, same), storedInstallation(false, same))

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if strings.Contains(calls(f), "/config") {
		t.Errorf("calls %q: the config was saved though it didn't change", calls(f))
	}
}

// The update did what was asked, and the addon doesn't run: a warning with the reason, as after
// a create.
func TestMarketplaceInstallationResource_UpdateWarnsWhenTheAddonDidNotLoad(t *testing.T) {
	f := &fakeMarketplace{enabled: true, configBody: `{"loaded":false}`, storedStatus: "error", storedLastError: "the Jira URL isn't allowed"}

	resp, got := updateInstallation(t, f, storedInstallation(true, `{"base_url":"https://old.example.com"}`),
		storedInstallation(true, `{"base_url":"https://new.example.com"}`))

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	warning := diagText(resp.Diagnostics.Warnings())
	for _, want := range []string{"Addon installed but not running", `"jira-sync"`, "the Jira URL isn't allowed", "shoehorn addon status jira-sync"} {
		if !strings.Contains(warning, want) {
			t.Errorf("warning %q, want %q in it", warning, want)
		}
	}
	if got.AddonStatus.ValueString() != "error" {
		t.Errorf("addon_status in the state = %q, want error", got.AddonStatus.ValueString())
	}
}

// A switch that fails stops the update there: the config isn't saved for an addon in a state
// nobody asked for.
func TestMarketplaceInstallationResource_UpdateStopsWhenTheSwitchFails(t *testing.T) {
	f := &fakeMarketplace{enabled: false, enableStatus: http.StatusForbidden}

	resp, _ := updateInstallation(t, f, storedInstallation(false, `{"base_url":"https://old.example.com"}`),
		storedInstallation(true, `{"base_url":"https://new.example.com"}`))

	if !strings.Contains(diagText(resp.Diagnostics.Errors()), "Error Enabling Marketplace Item") {
		t.Fatalf("diagnostics: %v, want the enable's error", resp.Diagnostics)
	}
	if calls(f) != "POST /api/v1/marketplace/jira-sync/enable" {
		t.Errorf("calls %q, want the enable and nothing after it", calls(f))
	}
}

func TestMarketplaceInstallationResource_DeleteUninstalls(t *testing.T) {
	f := &fakeMarketplace{}

	resp := deleteInstallation(t, f)

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if calls(f) != "DELETE /api/v1/marketplace/jira-sync/uninstall" {
		t.Errorf("calls %q, want the uninstall", calls(f))
	}
}

// An installation that is already gone is what a destroy wants. Any other failure is reported,
// so that Terraform keeps the resource and tries again.
func TestMarketplaceInstallationResource_DeleteOfWhatIsGoneIsDone(t *testing.T) {
	if resp := deleteInstallation(t, &fakeMarketplace{uninstallStatus: http.StatusNotFound}); resp.Diagnostics.HasError() {
		t.Errorf("a 404: diagnostics %v, want none", resp.Diagnostics)
	}
	for _, status := range []int{http.StatusInternalServerError, http.StatusForbidden} {
		resp := deleteInstallation(t, &fakeMarketplace{uninstallStatus: status})
		if !strings.Contains(diagText(resp.Diagnostics.Errors()), "Error Uninstalling Marketplace Item") {
			t.Errorf("a %d: diagnostics %v, want the uninstall's error", status, resp.Diagnostics)
		}
	}
}

// `terraform import shoehorn_marketplace_installation.NAME <slug>`, which the "already installed"
// error tells people to run: the id given is the slug the next read asks Shoehorn for.
func TestMarketplaceInstallationResource_ImportTakesTheSlug(t *testing.T) {
	f := &fakeMarketplace{enabled: true, storedStatus: "running"}
	r := &MarketplaceInstallationResource{client: f.client(t)}
	ctx := context.Background()
	imported := &resource.ImportStateResponse{State: emptyState(t, r)}

	r.ImportState(ctx, resource.ImportStateRequest{ID: "jira-sync"}, imported)

	if imported.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", imported.Diagnostics)
	}
	var slug types.String
	if diags := imported.State.GetAttribute(ctx, path.Root("slug"), &slug); diags.HasError() || slug.ValueString() != "jira-sync" {
		t.Fatalf("slug after the import = %q (%v)", slug.ValueString(), diags)
	}

	// The read that follows an import fills in the rest.
	read := &resource.ReadResponse{State: imported.State}
	r.Read(ctx, resource.ReadRequest{State: imported.State}, read)
	if read.Diagnostics.HasError() {
		t.Fatalf("the read after the import: %v", read.Diagnostics)
	}
	got := modelOf(t, read.State)
	if got.ID.ValueString() != "inst-001" || !got.Enabled.ValueBool() || got.AddonStatus.ValueString() != "running" {
		t.Errorf("state after the import's read: id %q, enabled %v, addon_status %q", got.ID.ValueString(), got.Enabled, got.AddonStatus)
	}
	if calls(f) != "GET /api/v1/marketplace/installed/jira-sync" {
		t.Errorf("calls %q, want one read of the slug", calls(f))
	}
}
