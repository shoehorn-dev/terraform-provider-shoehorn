package resources

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

const (
	secretsRoute  = "/api/v1/marketplace/jira-sync/secrets"
	notInstalled  = `{"error":{"code":"ADDON_NOT_INSTALLED","message":"This addon isn't installed"}}`
	notDeclared   = `{"error":{"code":"SECRET_NOT_DECLARED","message":"\"api_tokn\" isn't a secret this addon declares. Its secrets: api_token."}}`
	plainNotFound = "404 page not found\n"
)

type secretCall struct {
	method, path string
	body         map[string]string
}

// secretStub answers the addon secrets routes: GET with listStatus/listBody, PUT with putStatus/
// putBody, DELETE with deleteStatus/deleteBody. A zero status means success.
type secretStub struct {
	listStatus, putStatus, deleteStatus int
	listBody, putBody, deleteBody       string
	calls                               []secretCall
}

func (s *secretStub) client(t *testing.T) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := secretCall{method: r.Method, path: r.URL.EscapedPath()}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &call.body); err != nil {
				t.Errorf("request body is not JSON: %v", err)
			}
		}
		s.calls = append(s.calls, call)
		status, body := http.StatusOK, s.listBody
		switch r.Method {
		case http.MethodGet:
			status = orDefault(s.listStatus, http.StatusOK)
		case http.MethodPut:
			status, body = orDefault(s.putStatus, http.StatusNoContent), s.putBody
		case http.MethodDelete:
			status, body = orDefault(s.deleteStatus, http.StatusNoContent), s.deleteBody
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return client.NewClient(srv.URL, "key", 5*time.Second)
}

func orDefault(status, def int) int {
	if status == 0 {
		return def
	}
	return status
}

func (s *secretStub) writes() []secretCall {
	var out []secretCall
	for _, c := range s.calls {
		if c.method != http.MethodGet {
			out = append(out, c)
		}
	}
	return out
}

// withValue is a secret set through `value`; withWriteOnly through `value_wo`, as Terraform sends
// it: the value in the configuration only, null in the plan.
func withValue(v string) AddonSecretResourceModel {
	return AddonSecretResourceModel{
		ID: types.StringUnknown(), AddonSlug: types.StringValue("jira-sync"), Key: types.StringValue("api_token"),
		Value: types.StringValue(v), ValueWO: types.StringNull(), ValueWOVersion: types.Int64Null(),
	}
}

func withWriteOnly(version int64) AddonSecretResourceModel {
	m := withValue("")
	m.Value = types.StringNull()
	m.ValueWOVersion = types.Int64Value(version)
	return m
}

func stored(m AddonSecretResourceModel) AddonSecretResourceModel {
	m.ID = types.StringValue("jira-sync/api_token")
	return m
}

func planOf(t *testing.T, r resource.Resource, m AddonSecretResourceModel) tfsdk.Plan {
	t.Helper()
	p := tfsdk.Plan{Schema: schemaOf(t, r)}
	if diags := p.Set(context.Background(), &m); diags.HasError() {
		t.Fatal(diags)
	}
	return p
}

// configOf builds a configuration; wo is the `value_wo` the practitioner wrote, if any.
func configOf(t *testing.T, r resource.Resource, m AddonSecretResourceModel, wo *string) tfsdk.Config {
	t.Helper()
	m.ID = types.StringNull()
	if wo != nil {
		m.ValueWO = types.StringValue(*wo)
	}
	p := planOf(t, r, m)
	return tfsdk.Config{Schema: p.Schema, Raw: p.Raw}
}

func emptyState(t *testing.T, r resource.Resource) tfsdk.State {
	t.Helper()
	s := schemaOf(t, r)
	return tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}
}

func ptr(s string) *string { return &s }

// diagText joins each diagnostic's summary and detail.
func diagText(d diag.Diagnostics) string {
	var b strings.Builder
	for _, x := range d {
		b.WriteString(x.Summary() + ": " + x.Detail() + "\n")
	}
	return b.String()
}

func newSecretResource(c *client.Client) *AddonSecretResource { return &AddonSecretResource{client: c} }

func TestAddonSecretResource_Schema(t *testing.T) {
	r := NewAddonSecretResource()
	if got := typeName(r); got != "shoehorn_addon_secret" {
		t.Fatalf("type name %q", got)
	}
	attrs := schemaOf(t, r).Attributes

	for _, name := range []string{"addon_slug", "key"} {
		a, ok := attrs[name].(schema.StringAttribute)
		if !ok || !a.Required || len(a.PlanModifiers) == 0 {
			t.Errorf("%s must be required and replace the resource: %+v", name, attrs[name])
		}
	}
	if v, ok := attrs["value"].(schema.StringAttribute); !ok || !v.Optional || !v.Sensitive || v.WriteOnly {
		t.Errorf("value must be optional, sensitive and stored: %+v", attrs["value"])
	}
	if wo, ok := attrs["value_wo"].(schema.StringAttribute); !ok || !wo.Optional || !wo.WriteOnly || wo.Computed {
		t.Errorf("value_wo must be optional and write-only: %+v", attrs["value_wo"])
	}
	if ver, ok := attrs["value_wo_version"].(schema.Int64Attribute); !ok || !ver.Optional || ver.WriteOnly {
		t.Errorf("value_wo_version must be optional and stored: %+v", attrs["value_wo_version"])
	}
	if id, ok := attrs["id"].(schema.StringAttribute); !ok || !id.Computed {
		t.Errorf("id must be computed: %+v", attrs["id"])
	}
}

func TestAddonSecretResource_ValidateConfig(t *testing.T) {
	cases := []struct {
		name    string
		model   AddonSecretResourceModel
		wo      *string
		wantErr string
	}{
		{"value", withValue("s3cret"), nil, ""},
		{"value_wo with a version", withWriteOnly(1), ptr("s3cret"), ""},
		{"neither", withWriteOnly(0), nil, "Set `value` or `value_wo`"},
		{"both", func() AddonSecretResourceModel { m := withValue("a"); m.ValueWOVersion = types.Int64Value(1); return m }(), ptr("b"), "Set `value` or `value_wo`, not both"},
		{"value_wo without a version", func() AddonSecretResourceModel { m := withWriteOnly(1); m.ValueWOVersion = types.Int64Null(); return m }(), ptr("s3cret"), "value_wo_version"},
		{"a version without value_wo", func() AddonSecretResourceModel { m := withValue("a"); m.ValueWOVersion = types.Int64Value(1); return m }(), nil, "value_wo_version"},
		{"unknown value counts as set", func() AddonSecretResourceModel { m := withValue(""); m.Value = types.StringUnknown(); return m }(), nil, ""},
	}
	r := newSecretResource(nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.model
			if tc.name == "neither" {
				m.ValueWOVersion = types.Int64Null()
			}
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: configOf(t, r, m, tc.wo)}, resp)
			if tc.wantErr == "" {
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected: %v", resp.Diagnostics)
				}
				return
			}
			if !resp.Diagnostics.HasError() || !strings.Contains(diagText(resp.Diagnostics.Errors()), tc.wantErr) {
				t.Fatalf("want an error with %q, got %v", tc.wantErr, resp.Diagnostics)
			}
		})
	}
}

func TestAddonSecretKeyValidator(t *testing.T) {
	cases := map[string]bool{
		"api_token":              true,
		"JIRA-Token.v2":          true,
		"":                       false,
		strings.Repeat("k", 128): true,
		strings.Repeat("k", 129): false,
		"a/b":                    false,
		`a\b`:                    false,
		"a..b":                   false,
		"tab\there":              false,
		"del\x7f":                false,
	}
	for key, ok := range cases {
		resp := &validator.StringResponse{}
		addonSecretKeyValidator{}.ValidateString(context.Background(), validator.StringRequest{
			Path: path.Root("key"), ConfigValue: types.StringValue(key),
		}, resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("key %q: valid=%v, diags %v", key, ok, resp.Diagnostics)
		}
	}
	resp := &validator.StringResponse{}
	addonSecretKeyValidator{}.ValidateString(context.Background(), validator.StringRequest{
		Path: path.Root("key"), ConfigValue: types.StringUnknown(),
	}, resp)
	if resp.Diagnostics.HasError() {
		t.Error("an unknown key is checked once it's known, not refused")
	}
}

func TestAddonSecretResource_CreateWithValue(t *testing.T) {
	stub := &secretStub{}
	r := newSecretResource(stub.client(t))
	m := withValue("s3cret")
	resp := &resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: planOf(t, r, m), Config: configOf(t, r, m, nil)}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	w := stub.writes()
	if len(w) != 1 || w[0].method != http.MethodPut || w[0].path != secretsRoute ||
		w[0].body["key"] != "api_token" || w[0].body["value"] != "s3cret" {
		t.Fatalf("writes %+v", w)
	}
	var got AddonSecretResourceModel
	resp.State.Get(context.Background(), &got)
	if got.ID.ValueString() != "jira-sync/api_token" || got.Value.ValueString() != "s3cret" {
		t.Fatalf("state %+v", got)
	}
}

func TestAddonSecretResource_CreateWithWriteOnlyValue(t *testing.T) {
	stub := &secretStub{}
	r := newSecretResource(stub.client(t))
	m := withWriteOnly(1)
	resp := &resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: planOf(t, r, m), Config: configOf(t, r, m, ptr("from-config"))}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if w := stub.writes(); len(w) != 1 || w[0].body["value"] != "from-config" {
		t.Fatalf("value_wo must come from the configuration: %+v", w)
	}
	var got AddonSecretResourceModel
	resp.State.Get(context.Background(), &got)
	if !got.ValueWO.IsNull() || !got.Value.IsNull() || got.ValueWOVersion.ValueInt64() != 1 {
		t.Fatalf("state must hold the version and no value: %+v", got)
	}
}

func TestAddonSecretResource_CreateErrorsKeepShoehornsMessage(t *testing.T) {
	cases := map[string]struct {
		stub secretStub
		want string
	}{
		"not installed": {secretStub{putStatus: http.StatusNotFound, putBody: notInstalled}, "shoehorn_marketplace_installation"},
		"not declared":  {secretStub{putStatus: http.StatusUnprocessableEntity, putBody: notDeclared}, "Its secrets: api_token."},
		"old Shoehorn":  {secretStub{putStatus: http.StatusNotFound, putBody: plainNotFound}, "0.8.0"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stub := tc.stub
			r := newSecretResource(stub.client(t))
			m := withValue("s3cret")
			resp := &resource.CreateResponse{State: emptyState(t, r)}
			r.Create(context.Background(), resource.CreateRequest{Plan: planOf(t, r, m), Config: configOf(t, r, m, nil)}, resp)
			if !resp.Diagnostics.HasError() || !strings.Contains(diagText(resp.Diagnostics.Errors()), tc.want) {
				t.Fatalf("want an error with %q, got %v", tc.want, resp.Diagnostics)
			}
			if strings.Contains(diagText(resp.Diagnostics), "s3cret") {
				t.Fatal("a diagnostic carries the secret")
			}
			if !resp.State.Raw.IsNull() {
				t.Fatal("a failed create must not save state")
			}
		})
	}
}

func TestAddonSecretResource_Read(t *testing.T) {
	cases := map[string]struct {
		stub        secretStub
		wantRemoved bool
		wantErr     string
	}{
		"still set":     {secretStub{listBody: `{"keys":["api_token","other"]}`}, false, ""},
		"deleted":       {secretStub{listBody: `{"keys":["other"]}`}, true, ""},
		"no keys":       {secretStub{listBody: `{"keys":[]}`}, true, ""},
		"not installed": {secretStub{listStatus: http.StatusNotFound, listBody: notInstalled}, true, ""},
		"old Shoehorn":  {secretStub{listStatus: http.StatusNotFound, listBody: plainNotFound}, false, "0.8.0"},
		"forbidden": {secretStub{listStatus: http.StatusForbidden,
			listBody: `{"error":{"code":"FORBIDDEN","message":"needs marketplace:write"}}`}, false, "marketplace:write"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stub := tc.stub
			r := newSecretResource(stub.client(t))
			resp, removed := readInto(t, r, stateOf(t, r, stored(withValue("s3cret"))))
			if tc.wantErr != "" {
				if !resp.Diagnostics.HasError() || !strings.Contains(diagText(resp.Diagnostics.Errors()), tc.wantErr) {
					t.Fatalf("want an error with %q, got %v", tc.wantErr, resp.Diagnostics)
				}
				if removed {
					t.Fatal("an error must keep state")
				}
				return
			}
			if resp.Diagnostics.HasError() || removed != tc.wantRemoved {
				t.Fatalf("diags %v removed %v, want removed %v", resp.Diagnostics, removed, tc.wantRemoved)
			}
			if !removed {
				var got AddonSecretResourceModel
				resp.State.Get(context.Background(), &got)
				if got.Value.ValueString() != "s3cret" {
					t.Fatalf("read must keep the value it can't see: %+v", got)
				}
			}
		})
	}
}

func TestAddonSecretResource_Update(t *testing.T) {
	t.Run("a new value", func(t *testing.T) {
		stub := &secretStub{}
		r := newSecretResource(stub.client(t))
		m := withValue("rotated")
		resp := &resource.UpdateResponse{State: stateOf(t, r, stored(withValue("old")))}
		r.Update(context.Background(), resource.UpdateRequest{
			Plan: planOf(t, r, stored(m)), Config: configOf(t, r, m, nil), State: stateOf(t, r, stored(withValue("old"))),
		}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if w := stub.writes(); len(w) != 1 || w[0].method != http.MethodPut || w[0].body["value"] != "rotated" {
			t.Fatalf("writes %+v", w)
		}
	})
	t.Run("a version bump sends value_wo", func(t *testing.T) {
		stub := &secretStub{}
		r := newSecretResource(stub.client(t))
		m := withWriteOnly(2)
		resp := &resource.UpdateResponse{State: stateOf(t, r, stored(withWriteOnly(1)))}
		r.Update(context.Background(), resource.UpdateRequest{
			Plan: planOf(t, r, stored(m)), Config: configOf(t, r, m, ptr("rotated-wo")), State: stateOf(t, r, stored(withWriteOnly(1))),
		}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if w := stub.writes(); len(w) != 1 || w[0].body["value"] != "rotated-wo" {
			t.Fatalf("writes %+v", w)
		}
		var got AddonSecretResourceModel
		resp.State.Get(context.Background(), &got)
		if got.ValueWOVersion.ValueInt64() != 2 || !got.ValueWO.IsNull() {
			t.Fatalf("state %+v", got)
		}
	})
}

func TestAddonSecretResource_Delete(t *testing.T) {
	cases := map[string]struct {
		stub    secretStub
		wantErr string
	}{
		"deleted":       {secretStub{}, ""},
		"not installed": {secretStub{deleteStatus: http.StatusNotFound, deleteBody: notInstalled}, ""},
		"old Shoehorn":  {secretStub{deleteStatus: http.StatusNotFound, deleteBody: plainNotFound}, "0.8.0"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stub := tc.stub
			r := newSecretResource(stub.client(t))
			resp := &resource.DeleteResponse{}
			r.Delete(context.Background(), resource.DeleteRequest{State: stateOf(t, r, stored(withValue("s3cret")))}, resp)
			if w := stub.writes(); len(w) != 1 || w[0].method != http.MethodDelete || w[0].path != secretsRoute+"/api_token" {
				t.Fatalf("writes %+v", w)
			}
			if tc.wantErr == "" {
				if resp.Diagnostics.HasError() {
					t.Fatal(resp.Diagnostics)
				}
				return
			}
			if !strings.Contains(diagText(resp.Diagnostics.Errors()), tc.wantErr) {
				t.Fatalf("want an error with %q, got %v", tc.wantErr, resp.Diagnostics)
			}
		})
	}
}

func TestAddonSecretResource_ImportState(t *testing.T) {
	r := newSecretResource(nil)
	resp := &resource.ImportStateResponse{State: emptyState(t, r)}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "jira-sync/api_token"}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got AddonSecretResourceModel
	resp.State.Get(context.Background(), &got)
	if got.ID.ValueString() != "jira-sync/api_token" || got.AddonSlug.ValueString() != "jira-sync" || got.Key.ValueString() != "api_token" {
		t.Fatalf("imported %+v", got)
	}

	for _, bad := range []string{"jira-sync", "/api_token", "jira-sync/", "jira-sync/a/b", ""} {
		resp := &resource.ImportStateResponse{State: emptyState(t, r)}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: bad}, resp)
		if !resp.Diagnostics.HasError() || !strings.Contains(diagText(resp.Diagnostics.Errors()), "<addon_slug>/<key>") {
			t.Errorf("import id %q: want an error naming the format, got %v", bad, resp.Diagnostics)
		}
	}
}
