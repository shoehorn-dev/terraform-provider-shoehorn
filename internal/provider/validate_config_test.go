package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// validateResourceConfig runs a resource config through the provider server's
// ValidateResourceConfig, the same call Terraform makes for `terraform validate`
// and before every plan. Attributes left out of attrs are null, as they are
// when a practitioner omits them.
func validateResourceConfig(t *testing.T, typeName string, attrs map[string]tftypes.Value) []string {
	t.Helper()
	return validateResourceConfigFrom(t, typeName, attrs, nil)
}

// validateResourceConfigFrom is validateResourceConfig as a Terraform with the given client
// capabilities sends it. Nil is a Terraform before 1.11, which can't take write-only values.
func validateResourceConfigFrom(t *testing.T, typeName string, attrs map[string]tftypes.Value, caps *tfprotov6.ValidateResourceConfigClientCapabilities) []string {
	t.Helper()
	ctx := context.Background()

	srv, err := testAccProtoV6ProviderFactories()["shoehorn"]()
	if err != nil {
		t.Fatalf("provider server: %v", err)
	}
	schemaResp, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatalf("GetProviderSchema: %v", err)
	}
	resSchema, ok := schemaResp.ResourceSchemas[typeName]
	if !ok {
		t.Fatalf("resource %s not in the provider schema", typeName)
	}
	objType, ok := resSchema.ValueType().(tftypes.Object)
	if !ok {
		t.Fatalf("schema type is %T, want tftypes.Object", resSchema.ValueType())
	}

	vals := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for name, typ := range objType.AttributeTypes {
		if v, set := attrs[name]; set {
			vals[name] = v
		} else {
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	for name := range attrs {
		if _, known := objType.AttributeTypes[name]; !known {
			t.Fatalf("test sets %q, which is not in the %s schema", name, typeName)
		}
	}

	dv, err := tfprotov6.NewDynamicValue(objType, tftypes.NewValue(objType, vals))
	if err != nil {
		t.Fatalf("encode config: %v", err)
	}
	resp, err := srv.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{TypeName: typeName, Config: &dv, ClientCapabilities: caps})
	if err != nil {
		t.Fatalf("ValidateResourceConfig: %v", err)
	}
	var errs []string
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			errs = append(errs, d.Summary+": "+d.Detail)
		}
	}
	return errs
}

// blockValue builds a nested block value of the block's own type, with unset attributes null.
func blockValue(t *testing.T, typeName, block string, attrs map[string]tftypes.Value) tftypes.Value {
	t.Helper()
	srv, err := testAccProtoV6ProviderFactories()["shoehorn"]()
	if err != nil {
		t.Fatalf("provider server: %v", err)
	}
	schemaResp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatalf("GetProviderSchema: %v", err)
	}
	objType := schemaResp.ResourceSchemas[typeName].ValueType().(tftypes.Object)
	bt, ok := objType.AttributeTypes[block].(tftypes.Object)
	if !ok {
		t.Fatalf("block %q is %T, want tftypes.Object", block, objType.AttributeTypes[block])
	}
	vals := make(map[string]tftypes.Value, len(bt.AttributeTypes))
	for name, typ := range bt.AttributeTypes {
		if v, set := attrs[name]; set {
			vals[name] = v
		} else {
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tftypes.NewValue(bt, vals)
}

func str(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }

func subscriptionBase(channel string) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"scope":        str("team"),
		"scope_id":     str("11111111-1111-1111-1111-111111111111"),
		"name":         str("CVE alerts"),
		"event_types":  tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{str("security.cve")}),
		"min_severity": str("warning"),
		"cadence":      str("realtime"),
		"channel_type": str(channel),
	}
}

// Regression: with one channel block set, validation demanded the other
// block's required attributes ("Must set a configuration value for the
// slack.mode attribute"), so no subscription could be configured at all.
func TestNotificationSubscription_ValidateConfig_ChannelBlocks(t *testing.T) {
	const res = "shoehorn_notification_subscription"
	slackWebhook := map[string]tftypes.Value{"mode": str("webhook"), "url_secret": str("secret://slack-webhook")}
	slackBot := map[string]tftypes.Value{"mode": str("bot"), "channel": str("#alerts"), "token_secret": str("secret://slack-bot")}
	webhook := map[string]tftypes.Value{"url": str("https://ops.example.com/hook"), "signing_secret": str("env://SIGNING")}

	tests := []struct {
		name    string
		channel string
		blocks  map[string]map[string]tftypes.Value
		wantErr string // substring of an expected error; empty means valid
	}{
		{"webhook block alone is valid", "webhook", map[string]map[string]tftypes.Value{"webhook": webhook}, ""},
		{"slack webhook mode alone is valid", "slack", map[string]map[string]tftypes.Value{"slack": slackWebhook}, ""},
		{"slack bot mode alone is valid", "slack", map[string]map[string]tftypes.Value{"slack": slackBot}, ""},
		{"inapp needs no block", "inapp", nil, ""},
		{"email block alone is valid", "email", map[string]map[string]tftypes.Value{"email": {}}, ""},
		{"webhook channel without its block", "webhook", nil, "webhook"},
		{"slack channel without its block", "slack", nil, "slack"},
		{"webhook without url", "webhook", map[string]map[string]tftypes.Value{"webhook": {"signing_secret": str("env://SIGNING")}}, "url"},
		{"webhook without signing_secret", "webhook", map[string]map[string]tftypes.Value{"webhook": {"url": str("https://ops.example.com/hook")}}, "signing_secret"},
		{"slack without mode", "slack", map[string]map[string]tftypes.Value{"slack": {"url_secret": str("secret://x")}}, "mode"},
		{"slack webhook mode without url_secret", "slack", map[string]map[string]tftypes.Value{"slack": {"mode": str("webhook")}}, "url_secret"},
		{"slack bot mode without token_secret", "slack", map[string]map[string]tftypes.Value{"slack": {"mode": str("bot"), "channel": str("#alerts")}}, "token_secret"},
		{"slack bot mode without channel", "slack", map[string]map[string]tftypes.Value{"slack": {"mode": str("bot"), "token_secret": str("secret://x")}}, "channel"},
		{"a block for another channel is refused", "slack", map[string]map[string]tftypes.Value{"slack": slackWebhook, "webhook": webhook}, "webhook"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attrs := subscriptionBase(tt.channel)
			for block, vals := range tt.blocks {
				attrs[block] = blockValue(t, res, block, vals)
			}
			errs := validateResourceConfig(t, res, attrs)
			if tt.wantErr == "" {
				if len(errs) > 0 {
					t.Fatalf("expected a valid config, got: %v", errs)
				}
				return
			}
			if len(errs) == 0 {
				t.Fatalf("expected an error mentioning %q, got none", tt.wantErr)
			}
			if !strings.Contains(strings.Join(errs, "\n"), tt.wantErr) {
				t.Errorf("errors %v do not mention %q", errs, tt.wantErr)
			}
		})
	}
}

func strList(vals ...string) tftypes.Value {
	out := make([]tftypes.Value, len(vals))
	for i, v := range vals {
		out[i] = str(v)
	}
	return tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, out)
}

// Regression: the resource had no way to say what a policy applies to, and
// Forge refuses a policy without a condition, so every create failed.
func TestForgeApprovalPolicy_ValidateConfig_NeedsACondition(t *testing.T) {
	const res = "shoehorn_forge_approval_policy"
	stepType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"name": tftypes.String, "description": tftypes.String,
		"approvers": tftypes.List{ElementType: tftypes.String}, "required_count": tftypes.Number,
	}}
	steps := tftypes.NewValue(tftypes.List{ElementType: stepType}, []tftypes.Value{
		tftypes.NewValue(stepType, map[string]tftypes.Value{
			"name": str("Lead"), "description": tftypes.NewValue(tftypes.String, nil),
			"approvers": strList("lead@example.com"), "required_count": tftypes.NewValue(tftypes.Number, 1),
		}),
	})
	base := func() map[string]tftypes.Value {
		return map[string]tftypes.Value{"name": str("Production changes"), "steps": steps}
	}

	tests := []struct {
		name    string
		add     map[string]tftypes.Value
		wantErr string
	}{
		{"no condition is refused", nil, "actions"},
		{"empty lists are refused", map[string]tftypes.Value{"actions": strList(), "mold_slugs": strList()}, "actions"},
		{"actions alone is valid", map[string]tftypes.Value{"actions": strList("github.repo.create")}, ""},
		{"mold_slugs alone is valid", map[string]tftypes.Value{"mold_slugs": strList("create-github-repo")}, ""},
		{"both is valid", map[string]tftypes.Value{"actions": strList("github.repo.create"), "mold_slugs": strList("create-github-repo")}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attrs := base()
			for k, v := range tt.add {
				attrs[k] = v
			}
			errs := validateResourceConfig(t, res, attrs)
			if tt.wantErr == "" {
				if len(errs) > 0 {
					t.Fatalf("expected a valid config, got: %v", errs)
				}
				return
			}
			if len(errs) == 0 || !strings.Contains(strings.Join(errs, " | "), tt.wantErr) {
				t.Errorf("errors %v do not mention %q", errs, tt.wantErr)
			}
		})
	}
}

// value_wo works from Terraform 1.11; an older Terraform is told so, and can still use value.
func TestAddonSecret_ValidateConfig_ByTerraformVersion(t *testing.T) {
	const res = "shoehorn_addon_secret"
	tf111 := &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true}
	base := func(add map[string]tftypes.Value) map[string]tftypes.Value {
		attrs := map[string]tftypes.Value{"addon_slug": str("jira-sync"), "key": str("api_token")}
		for k, v := range add {
			attrs[k] = v
		}
		return attrs
	}
	version := func(n int) tftypes.Value { return tftypes.NewValue(tftypes.Number, n) }

	tests := []struct {
		name    string
		attrs   map[string]tftypes.Value
		caps    *tfprotov6.ValidateResourceConfigClientCapabilities
		wantErr string
	}{
		{"value on Terraform 1.11", base(map[string]tftypes.Value{"value": str("s3cret")}), tf111, ""},
		{"value on an older Terraform", base(map[string]tftypes.Value{"value": str("s3cret")}), nil, ""},
		{"value_wo on Terraform 1.11", base(map[string]tftypes.Value{"value_wo": str("s3cret"), "value_wo_version": version(1)}), tf111, ""},
		{"value_wo on an older Terraform", base(map[string]tftypes.Value{"value_wo": str("s3cret"), "value_wo_version": version(1)}), nil, "1.11"},
		{"no value", base(nil), tf111, "Set `value` or `value_wo`"},
		{"a bad key", map[string]tftypes.Value{"addon_slug": str("jira-sync"), "key": str("../x"), "value": str("v")}, tf111, "Invalid Secret Key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := validateResourceConfigFrom(t, res, tt.attrs, tt.caps)
			if tt.wantErr == "" {
				if len(errs) > 0 {
					t.Fatalf("expected a valid config, got: %v", errs)
				}
				return
			}
			if !strings.Contains(strings.Join(errs, " | "), tt.wantErr) {
				t.Errorf("errors %v do not mention %q", errs, tt.wantErr)
			}
		})
	}
}

// A value that is not known until apply is not a missing or misplaced one.
func TestValidateConfig_UnknownValuesAreLeftForApply(t *testing.T) {
	t.Run("approval policy with an unknown actions list", func(t *testing.T) {
		stepType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
			"name": tftypes.String, "description": tftypes.String,
			"approvers": tftypes.List{ElementType: tftypes.String}, "required_count": tftypes.Number,
		}}
		steps := tftypes.NewValue(tftypes.List{ElementType: stepType}, []tftypes.Value{
			tftypes.NewValue(stepType, map[string]tftypes.Value{
				"name": str("Lead"), "description": tftypes.NewValue(tftypes.String, nil),
				"approvers": strList("lead@example.com"), "required_count": tftypes.NewValue(tftypes.Number, 1),
			}),
		})
		errs := validateResourceConfig(t, "shoehorn_forge_approval_policy", map[string]tftypes.Value{
			"name":    str("Production changes"),
			"steps":   steps,
			"actions": tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, tftypes.UnknownValue),
		})
		if len(errs) > 0 {
			t.Errorf("an unknown actions list was refused: %v", errs)
		}
	})

	t.Run("subscription with an unknown channel_type", func(t *testing.T) {
		const res = "shoehorn_notification_subscription"
		attrs := subscriptionBase("slack")
		attrs["channel_type"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
		attrs["slack"] = blockValue(t, res, "slack", map[string]tftypes.Value{
			"mode": str("webhook"), "url_secret": str("secret://slack-webhook"),
		})
		if errs := validateResourceConfig(t, res, attrs); len(errs) > 0 {
			t.Errorf("an unknown channel_type was refused: %v", errs)
		}
	})
}
