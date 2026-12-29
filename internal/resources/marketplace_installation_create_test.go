package resources

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

// fakeMarketplace answers as Shoehorn 0.8.0 does: an install with the installation and whether it
// loaded, a config save with whether it loaded and nothing else, and a read with the installation
// as it is stored.
type fakeMarketplace struct {
	installStatus    int    // 0 answers 201 with the installation
	installRefusal   string // the body with installStatus; empty: already installed
	installLoadError string // why the install didn't load, "" when it did
	configStatus     int    // 0 answers 200
	configBody       string // the config save's answer; "" answers a 204 without a body, as 0.7 did
	storedStatus     string // addonStatus of a read after the config save
	storedLastError  string // lastError of a read, for an addon that didn't load
	readStatus       int    // 0 answers 200 with the installation
	enableStatus     int    // 0 answers 200
	uninstallStatus  int    // 0 answers 204

	calls   []string
	enabled bool
	// config is what Shoehorn stores. A read answers with it, unless hidesConfig: Shoehorn leaves
	// the settings out for a key that may read addons and not manage them.
	config      map[string]any
	hidesConfig bool
	configSent  string // the body of the last config save, as it was sent
}

func (f *fakeMarketplace) installation(status string) map[string]any {
	answer := map[string]any{
		"id": "inst-001", "itemSlug": "jira-sync", "itemKind": "addon", "itemVersion": "1.2.0",
		"enabled": f.enabled, "syncStatus": "pending", "addonStatus": status, "installedBy": "ci@example.com",
		"createdAt": "2026-12-27T04:00:00Z", "updatedAt": "2026-12-27T04:00:01Z",
	}
	if f.storedLastError != "" {
		answer["lastError"] = f.storedLastError
	}
	if f.config != nil && !f.hidesConfig {
		answer["config"] = f.config
	}
	return answer
}

// refuse answers with status and Shoehorn's error body for it.
func refuse(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
	code := map[int]string{http.StatusNotFound: "NOT_FOUND", http.StatusForbidden: "FORBIDDEN"}[status]
	if code == "" {
		code = "INTERNAL_ERROR"
	}
	_, _ = io.WriteString(w, `{"error":{"code":"`+code+`","message":"refused by the test"}}`)
}

func (f *fakeMarketplace) client(t *testing.T) *client.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/marketplace/install":
			if f.installStatus != 0 {
				w.WriteHeader(f.installStatus)
				refusal := f.installRefusal
				if refusal == "" {
					refusal = `{"error":{"code":"CONFLICT","message":"Item is already installed"}}`
				}
				_, _ = io.WriteString(w, refusal)
				return
			}
			f.enabled = true
			answer := f.installation("running")
			answer["loaded"] = f.installLoadError == ""
			if f.installLoadError != "" {
				answer["addonStatus"], answer["loadError"] = "error", f.installLoadError
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(answer)
		case "POST /api/v1/marketplace/jira-sync/disable":
			f.enabled = false
			w.WriteHeader(http.StatusNoContent)
		case "POST /api/v1/marketplace/jira-sync/enable":
			if f.enableStatus != 0 {
				refuse(w, f.enableStatus)
				return
			}
			f.enabled = true
			_, _ = io.WriteString(w, `{"loaded":true}`)
		case "DELETE /api/v1/marketplace/jira-sync/uninstall":
			if f.uninstallStatus != 0 {
				refuse(w, f.uninstallStatus)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "PUT /api/v1/marketplace/jira-sync/config":
			var body struct {
				Config map[string]any `json:"config"`
			}
			raw, _ := io.ReadAll(r.Body)
			f.configSent = string(raw)
			// Shoehorn keeps a number's digits, so the fake does too.
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			_ = decoder.Decode(&body)
			f.config = body.Config
			switch {
			case f.configStatus != 0:
				w.WriteHeader(f.configStatus)
				_, _ = io.WriteString(w, `{"error":{"code":"INTERNAL_ERROR","message":"Failed to update config"}}`)
			case f.configBody == "":
				w.WriteHeader(http.StatusNoContent)
			default:
				_, _ = io.WriteString(w, f.configBody)
			}
		case "GET /api/v1/marketplace/installed/jira-sync":
			if f.readStatus != 0 {
				refuse(w, f.readStatus)
				return
			}
			status := f.storedStatus
			if !f.enabled {
				status = "stopped"
			}
			_ = json.NewEncoder(w).Encode(f.installation(status))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return client.NewClient(server.URL, "key", 10*time.Second)
}

func createInstallation(t *testing.T, f *fakeMarketplace, m MarketplaceInstallationResourceModel) (*resource.CreateResponse, MarketplaceInstallationResourceModel) {
	t.Helper()
	r := &MarketplaceInstallationResource{client: f.client(t)}
	m.ID, m.Kind, m.Version, m.SyncStatus = types.StringUnknown(), types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
	m.AddonStatus, m.LastSyncReason = types.StringUnknown(), types.StringUnknown()
	m.InstalledBy, m.CreatedAt, m.UpdatedAt = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
	plan := tfsdk.Plan{Schema: schemaOf(t, r)}
	if diags := plan.Set(context.Background(), &m); diags.HasError() {
		t.Fatal(diags)
	}
	resp := &resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	var got MarketplaceInstallationResourceModel
	if !resp.State.Raw.IsNull() {
		if diags := resp.State.Get(context.Background(), &got); diags.HasError() {
			t.Fatal(diags)
		}
	}
	return resp, got
}

func installationWith(enabled bool, configJSON string) MarketplaceInstallationResourceModel {
	m := MarketplaceInstallationResourceModel{Slug: types.StringValue("jira-sync"), Enabled: types.BoolValue(enabled), ConfigJSON: types.StringNull()}
	if configJSON != "" {
		m.ConfigJSON = types.StringValue(configJSON)
	}
	return m
}

// Creating an installation with config_json took its state from the config save's answer. That
// answer says whether the addon loaded and nothing else, so the state got an empty id and slug and
// enabled false, against a plan that said "jira-sync" and true, and Terraform refused the apply as
// inconsistent (API-1). The state comes from a read of the installation now, as an update's does.
func TestMarketplaceInstallationResource_CreateWithConfig(t *testing.T) {
	f := &fakeMarketplace{configBody: `{"loaded":true}`, storedStatus: "running"}

	resp, got := createInstallation(t, f, installationWith(true, `{"base_url":"https://example.atlassian.net"}`))

	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 0 {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if got.ID.ValueString() != "inst-001" || got.Slug.ValueString() != "jira-sync" || !got.Enabled.ValueBool() ||
		got.Version.ValueString() != "1.2.0" || got.AddonStatus.ValueString() != "running" {
		t.Errorf("state %+v, want the installation as it reads", got)
	}
	if got.ConfigJSON.ValueString() != `{"base_url":"https://example.atlassian.net"}` {
		t.Errorf("config_json = %q, want what was planned", got.ConfigJSON.ValueString())
	}
	if f.config["base_url"] != "https://example.atlassian.net" {
		t.Errorf("config sent: %v", f.config)
	}
	want := "POST /api/v1/marketplace/install, PUT /api/v1/marketplace/jira-sync/config, GET /api/v1/marketplace/installed/jira-sync"
	if got := strings.Join(f.calls, ", "); got != want {
		t.Errorf("calls: %s\nwant:  %s", got, want)
	}
}

// What the apply says about an addon that doesn't run comes from the newest answer. An addon that
// needs its settings fails to load at install and loads when they are saved: that is no warning.
func TestMarketplaceInstallationResource_CreateWarnsByTheNewestAnswer(t *testing.T) {
	cases := map[string]struct {
		fake     fakeMarketplace
		model    MarketplaceInstallationResourceModel
		wantWarn string // "" for none
		wantNot  string
	}{
		"didn't load at install, loads with its settings": {
			fakeMarketplace{installLoadError: "config: base_url is required", configBody: `{"loaded":true}`, storedStatus: "running"},
			installationWith(true, `{"base_url":"https://example.atlassian.net"}`), "", "",
		},
		"loads at install, not with its settings": {
			fakeMarketplace{configBody: `{"loaded":false,"loadError":"SyntaxError in addon.js:41"}`, storedStatus: "error"},
			installationWith(true, `{"base_url":"x"}`), "SyntaxError in addon.js:41", "",
		},
		"neither": {
			fakeMarketplace{installLoadError: "first reason", configBody: `{"loaded":false,"loadError":"second reason"}`, storedStatus: "error"},
			installationWith(true, `{"base_url":"x"}`), "second reason", "first reason",
		},
		"no settings, didn't load": {
			fakeMarketplace{installLoadError: "SyntaxError in addon.js:41"},
			installationWith(true, ""), "SyntaxError in addon.js:41", "",
		},
		"no settings, loaded": {fakeMarketplace{}, installationWith(true, ""), "", ""},
		// A resource with enabled = false asks for an addon that doesn't run.
		"disabled, and it hadn't loaded": {
			fakeMarketplace{installLoadError: "config: base_url is required"},
			installationWith(false, ""), "", "",
		},
		"disabled, with settings": {
			fakeMarketplace{installLoadError: "config: base_url is required", configBody: `{"loaded":false}`, storedStatus: "running"},
			installationWith(false, `{"base_url":"x"}`), "", "",
		},
		// Shoehorn before 0.8.0 answered a config save with 204 and no body.
		"an older Shoehorn": {
			fakeMarketplace{configBody: "", storedStatus: ""},
			installationWith(true, `{"base_url":"x"}`), "", "",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resp, got := createInstallation(t, &tc.fake, tc.model)
			if resp.Diagnostics.HasError() {
				t.Fatalf("diagnostics: %v", resp.Diagnostics)
			}
			warnings := diagText(resp.Diagnostics.Warnings())
			if tc.wantWarn == "" && warnings != "" {
				t.Errorf("warned: %s", warnings)
			}
			if tc.wantWarn != "" && (resp.Diagnostics.WarningsCount() != 1 || !strings.Contains(warnings, tc.wantWarn)) {
				t.Errorf("warnings %q, want one with %q", warnings, tc.wantWarn)
			}
			if tc.wantNot != "" && strings.Contains(warnings, tc.wantNot) {
				t.Errorf("warnings %q carry the older reason %q", warnings, tc.wantNot)
			}
			if got.ID.ValueString() != "inst-001" || got.Slug.ValueString() != "jira-sync" || got.Enabled.ValueBool() != tc.model.Enabled.ValueBool() {
				t.Errorf("state %+v", got)
			}
		})
	}
}

// A config save that fails leaves the installation in the state, so the next apply saves the
// config and doesn't install again.
func TestMarketplaceInstallationResource_CreateKeepsTheInstallationWhenConfigFails(t *testing.T) {
	f := &fakeMarketplace{configStatus: http.StatusInternalServerError}

	resp, got := createInstallation(t, f, installationWith(true, `{"base_url":"x"}`))

	if !resp.Diagnostics.HasError() || !strings.Contains(diagText(resp.Diagnostics.Errors()), "Could not update config") {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if got.ID.ValueString() != "inst-001" || got.Slug.ValueString() != "jira-sync" {
		t.Errorf("state %+v, want the installation", got)
	}
}

// config_json that isn't a JSON object is refused before anything is installed. It was parsed
// after the install: the addon was installed and loaded, the apply failed, and Terraform marked
// the resource tainted, so the next apply uninstalled it, with its secrets and its entities, and
// installed it again (EH-15).
func TestMarketplaceInstallationResource_CreateRefusesBadConfigBeforeItInstalls(t *testing.T) {
	for name, config := range map[string]string{
		"not JSON":  `{a: 1}`,
		"a list":    `["a", 1]`,
		"a text":    `"https://example.atlassian.net"`,
		"cut short": `{"base_url": "https://example.atlassian.net"`,
		// Out of range: past a float, which config_json never took, and more digits after the
		// point than Shoehorn's database keeps, where the save would fail after the install
		// (review of W5.5, S-1 and T-1).
		"a number past a float":                 `{"retries": 1e400}`,
		"a number with too many decimal places": `{"ratio": 1e-20000}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeMarketplace{}

			resp, _ := createInstallation(t, f, installationWith(true, config))

			if !resp.Diagnostics.HasError() || !strings.Contains(diagText(resp.Diagnostics.Errors()), "Invalid Config JSON") {
				t.Fatalf("diagnostics: %v, want Invalid Config JSON", resp.Diagnostics)
			}
			if len(f.calls) != 0 {
				t.Errorf("calls: %v, want none: nothing is installed for a config that can't be sent", f.calls)
			}
			if !resp.State.Raw.IsNull() {
				t.Error("the state holds a resource that was never created")
			}
		})
	}
}

// The same at plan, where it costs nothing: `terraform validate` and `plan` refuse it.
func TestConfigJSONValidator(t *testing.T) {
	for name, tc := range map[string]struct {
		value   types.String
		wantErr bool
	}{
		"an object":       {types.StringValue(`{"base_url": "https://example.atlassian.net", "page": 50}`), false},
		"an empty object": {types.StringValue(`{}`), false},
		"not set":         {types.StringNull(), false},
		"not known yet":   {types.StringUnknown(), false},
		"not JSON":        {types.StringValue(`{a: 1}`), true},
		"a list":          {types.StringValue(`[1]`), true},
		"a text":          {types.StringValue(`"x"`), true},
		"null":            {types.StringValue(`null`), true},
		"empty":           {types.StringValue(``), true},
		"cut short":       {types.StringValue(`{"base_url": "https://example.atlassian.net"`), true},
	} {
		t.Run(name, func(t *testing.T) {
			resp := &validator.StringResponse{}

			configJSONValidator{}.ValidateString(context.Background(), validator.StringRequest{
				Path: path.Root("config_json"), ConfigValue: tc.value,
			}, resp)

			if resp.Diagnostics.HasError() != tc.wantErr {
				t.Errorf("diagnostics: %v, want an error: %v", resp.Diagnostics, tc.wantErr)
			}
			// The value is sensitive: what is wrong with it is said without repeating it.
			if text := diagText(resp.Diagnostics); tc.wantErr && strings.Contains(text, "example.atlassian.net") {
				t.Errorf("the diagnostic repeats the value: %s", text)
			}
		})
	}
}

func TestMarketplaceInstallationResource_Schema_ConfigJSONIsCheckedAtPlan(t *testing.T) {
	attr := schemaOf(t, NewMarketplaceInstallationResource()).Attributes["config_json"].(schema.StringAttribute)
	if len(attr.Validators) != 1 {
		t.Fatalf("config_json has %d validators, want the JSON object check", len(attr.Validators))
	}
	if _, ok := attr.Validators[0].(configJSONValidator); !ok {
		t.Errorf("config_json is validated by %T", attr.Validators[0])
	}
}

// An item that is already installed is no plain failure. It happens when an install worked and
// its answer was lost (the client sends it again and gets 409), and when the item was installed
// outside Terraform. The error said "Item is already installed" at every apply from then on and
// nothing about the way out (EH-16). Terraform doesn't take the installation over by itself: the
// error names the import, and the commonest cause: the first publish of an addon with the CLI
// installs it (SDK-094).
func TestMarketplaceInstallationResource_CreateOfAnInstalledItemSaysToImportIt(t *testing.T) {
	f := &fakeMarketplace{installStatus: http.StatusConflict}

	resp, _ := createInstallation(t, f, installationWith(true, `{"base_url":"x"}`))

	text := diagText(resp.Diagnostics.Errors())
	for _, want := range []string{
		"Marketplace Item Already Installed", `"jira-sync"`, "terraform import shoehorn_marketplace_installation.", " jira-sync",
		"shoehorn addon publish", "import block",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("error %q, want %q in it", text, want)
		}
	}
	if got := strings.Join(f.calls, ", "); got != "POST /api/v1/marketplace/install" {
		t.Errorf("calls: %s, want the install and nothing after it", got)
	}
	if !resp.State.Raw.IsNull() {
		t.Error("the state holds an installation Terraform didn't make")
	}
}

// A 409 that isn't "already installed" keeps Shoehorn's reason: there is nothing to import.
func TestMarketplaceInstallationResource_CreateOfAnItemThatCantBeInstalledSaysWhy(t *testing.T) {
	for code, reason := range map[string]string{
		"ITEM_RETIRED": "This item is retired, so it can't be installed.",
		"ADDONS_OFF":   "Addons are turned off.",
	} {
		f := &fakeMarketplace{installStatus: http.StatusConflict, installRefusal: `{"error":{"code":"` + code + `","message":"` + reason + `"}}`}

		resp, _ := createInstallation(t, f, installationWith(true, ""))

		text := diagText(resp.Diagnostics.Errors())
		if !strings.Contains(text, reason) || strings.Contains(text, "import") {
			t.Errorf("%s: error %q, want the reason and no import", code, text)
		}
	}
}

// Any other refusal of the install stays what it was.
func TestMarketplaceInstallationResource_CreateReportsAnyOtherInstallFailure(t *testing.T) {
	f := &fakeMarketplace{installStatus: http.StatusForbidden}

	resp, _ := createInstallation(t, f, installationWith(true, ""))

	text := diagText(resp.Diagnostics.Errors())
	if !strings.Contains(text, "Error Installing Marketplace Item") || strings.Contains(text, "terraform import") {
		t.Errorf("error %q", text)
	}
}

// An update checks the config first too: a bad one changes nothing, where it used to switch the
// addon on or off and then fail.
func TestMarketplaceInstallationResource_UpdateRefusesBadConfigBeforeItChangesAnything(t *testing.T) {
	f := &fakeMarketplace{}
	r := &MarketplaceInstallationResource{client: f.client(t)}
	ctx := context.Background()
	stored := func(enabled bool, config string) MarketplaceInstallationResourceModel {
		m := installationWith(enabled, config)
		m.ID, m.Kind, m.Version, m.SyncStatus = types.StringValue("inst-001"), types.StringValue("addon"), types.StringValue("1.2.0"), types.StringValue("pending")
		m.AddonStatus, m.LastSyncReason = types.StringValue("running"), types.StringNull()
		m.InstalledBy, m.CreatedAt, m.UpdatedAt = types.StringValue("ci@example.com"), types.StringValue("2026-12-27T04:00:00Z"), types.StringValue("2026-12-27T04:00:01Z")
		return m
	}
	before, after := stored(true, `{"base_url":"x"}`), stored(false, `{base_url: "x"}`)
	state := emptyState(t, r)
	if diags := state.Set(ctx, &before); diags.HasError() {
		t.Fatal(diags)
	}
	plan := tfsdk.Plan{Schema: schemaOf(t, r)}
	if diags := plan.Set(ctx, &after); diags.HasError() {
		t.Fatal(diags)
	}
	resp := &resource.UpdateResponse{State: state}

	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, resp)

	if !strings.Contains(diagText(resp.Diagnostics.Errors()), "Invalid Config JSON") {
		t.Fatalf("diagnostics: %v, want Invalid Config JSON", resp.Diagnostics)
	}
	if len(f.calls) != 0 {
		t.Errorf("calls: %v, want none: the addon wasn't to be disabled for a config that can't be sent", f.calls)
	}
}
