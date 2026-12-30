package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The plan of a shoehorn_marketplace_installation as Terraform gets it: through the provider
// server's PlanResourceChange, with everything the framework does around the resource's own code.
// A test of config_json's plan modifier alone passed while Terraform still planned an update for
// the same settings in another spelling: the framework had marked the read-only attributes "known
// after apply" before the modifier ran (found with the Terraform CLI, W5.5).

const installationType = "shoehorn_marketplace_installation"

// installedState is an installation as the state holds it: stateJSON is its config_json.
func installedState(enabled bool, stateJSON tftypes.Value) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"id": str("inst-001"), "slug": str("jira-sync"), "kind": str("addon"), "version": str("1.2.0"),
		"enabled": tftypes.NewValue(tftypes.Bool, enabled), "config_json": stateJSON,
		"sync_status": str("pending"), "addon_status": str("running"), "last_sync_reason": tftypes.NewValue(tftypes.String, nil),
		"installed_by": str("ci@example.com"), "created_at": str("2026-12-27T04:00:00Z"), "updated_at": str("2026-12-27T04:00:01Z"),
	}
}

// planInstallation plans a change from prior (nil for a create) to what config sets (nil for a
// destroy). The proposed new state is built as Terraform builds it: the configuration's values,
// and the state's values for the attributes the provider computes and the configuration leaves
// out. A destroy proposes nothing.
func planInstallation(t *testing.T, prior, config map[string]tftypes.Value) (planned map[string]tftypes.Value, unchanged bool) {
	t.Helper()
	planned, unchanged, replaces := planInstallationOrItsReplacement(t, prior, config)
	if len(replaces) != 0 {
		t.Fatalf("the plan replaces the installation: %v", replaces)
	}
	return planned, unchanged
}

// planInstallationOrItsReplacement is planInstallation for a change that may replace the
// installation: replaces names the attributes that make it so.
func planInstallationOrItsReplacement(t *testing.T, prior, config map[string]tftypes.Value) (planned map[string]tftypes.Value, unchanged bool, replaces []string) {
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
	resSchema, ok := schemaResp.ResourceSchemas[installationType]
	if !ok {
		t.Fatalf("resource %s not in the provider schema", installationType)
	}
	objType, ok := resSchema.ValueType().(tftypes.Object)
	if !ok {
		t.Fatalf("schema type is %T, want tftypes.Object", resSchema.ValueType())
	}
	computed := map[string]bool{}
	for _, attribute := range resSchema.Block.Attributes {
		computed[attribute.Name] = attribute.Computed
	}

	object := func(values map[string]tftypes.Value) tftypes.Value {
		if values == nil {
			return tftypes.NewValue(objType, nil)
		}
		all := make(map[string]tftypes.Value, len(objType.AttributeTypes))
		for name, typ := range objType.AttributeTypes {
			if v, set := values[name]; set {
				all[name] = v
			} else {
				all[name] = tftypes.NewValue(typ, nil)
			}
		}
		return tftypes.NewValue(objType, all)
	}
	var proposed map[string]tftypes.Value
	if config != nil {
		proposed = map[string]tftypes.Value{}
		for name := range objType.AttributeTypes {
			if v, set := config[name]; set && !v.IsNull() {
				proposed[name] = v
			} else if held, has := prior[name]; has && computed[name] {
				proposed[name] = held
			}
		}
	}
	encode := func(value tftypes.Value) *tfprotov6.DynamicValue {
		dv, err := tfprotov6.NewDynamicValue(objType, value)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return &dv
	}

	priorValue := object(prior)
	resp, err := srv.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: installationType, PriorState: encode(priorValue), ProposedNewState: encode(object(proposed)), Config: encode(object(config)),
	})
	if err != nil {
		t.Fatalf("PlanResourceChange: %v", err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("the plan failed: %s: %s", d.Summary, d.Detail)
		}
	}
	for _, attribute := range resp.RequiresReplace {
		replaces = append(replaces, attribute.String())
	}
	plannedValue, err := resp.PlannedState.Unmarshal(objType)
	if err != nil {
		t.Fatalf("decode the plan: %v", err)
	}
	if plannedValue.IsNull() {
		return nil, false, replaces
	}
	if err := plannedValue.As(&planned); err != nil {
		t.Fatalf("the plan as attributes: %v", err)
	}
	return planned, plannedValue.Equal(priorValue), replaces
}

func text(t *testing.T, value tftypes.Value) string {
	t.Helper()
	if !value.IsKnown() || value.IsNull() {
		t.Fatalf("value %s, want a text", value)
	}
	var s string
	if err := value.As(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// An imported installation has Shoehorn's spelling of its settings in the state, and the
// configuration has the user's. The same settings plan nothing: no attribute changes, and none
// turns "known after apply".
func TestMarketplaceInstallation_PlanOfTheSameSettingsInAnotherSpellingChangesNothing(t *testing.T) {
	const stored = `{"base_url":"https://example.atlassian.net","max_results":25}`
	spellings := map[string]string{
		"spaces":           `{ "base_url" : "https://example.atlassian.net", "max_results" : 25 }`,
		"another order":    `{"max_results":25,"base_url":"https://example.atlassian.net"}`,
		"a number as 25.0": `{"base_url":"https://example.atlassian.net","max_results":25.0}`,
		"the same text":    stored,
	}
	for name, written := range spellings {
		t.Run(name, func(t *testing.T) {
			planned, unchanged := planInstallation(t, installedState(true, str(stored)),
				map[string]tftypes.Value{"slug": str("jira-sync"), "config_json": str(written)})

			if !unchanged {
				t.Errorf("the plan differs from the state: %v", planned)
			}
			if got := text(t, planned["config_json"]); got != stored {
				t.Errorf("planned config_json = %s, want the state's %s", got, stored)
			}
		})
	}
}

// Other settings plan an update: the configuration's text, and the attributes Shoehorn sets are
// read again after the apply.
func TestMarketplaceInstallation_PlanOfOtherSettingsUpdates(t *testing.T) {
	const written = `{"base_url":"https://other.example.com"}`

	planned, unchanged := planInstallation(t, installedState(true, str(`{"base_url":"https://example.atlassian.net"}`)),
		map[string]tftypes.Value{"slug": str("jira-sync"), "config_json": str(written)})

	if unchanged {
		t.Fatal("the plan is the state, though the settings differ")
	}
	if got := text(t, planned["config_json"]); got != written {
		t.Errorf("planned config_json = %s, want the configuration's %s", got, written)
	}
	if planned["updated_at"].IsKnown() || planned["addon_status"].IsKnown() {
		t.Errorf("updated_at %s and addon_status %s are planned as known, though the update changes them", planned["updated_at"], planned["addon_status"])
	}
}

// Two ids of 19 digits that differ in the last one are other settings. Compared as floats they
// were the same, and the edit planned nothing (review of W5.5, R-1).
func TestMarketplaceInstallation_PlanSeesADigitChangeInALongNumber(t *testing.T) {
	const written = `{"guild":1234567890123456788}`

	planned, unchanged := planInstallation(t, installedState(true, str(`{"guild":1234567890123456789}`)),
		map[string]tftypes.Value{"slug": str("jira-sync"), "config_json": str(written)})

	if unchanged || text(t, planned["config_json"]) != written {
		t.Errorf("planned config_json = %s, unchanged %v; want the configuration's and an update", planned["config_json"], unchanged)
	}
}

// Another slug is another installation: the plan replaces this one, whatever else is the same.
// The step that makes a plan with nothing to change the state must not swallow that.
func TestMarketplaceInstallation_PlanOfAnotherSlugReplaces(t *testing.T) {
	const stored = `{"base_url":"https://example.atlassian.net"}`
	cases := map[string]tftypes.Value{
		"another slug":         str("other-addon"),
		"a slug not known yet": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
	}
	for name, slug := range cases {
		t.Run(name, func(t *testing.T) {
			planned, unchanged, replaces := planInstallationOrItsReplacement(t, installedState(true, str(stored)),
				map[string]tftypes.Value{"slug": slug, "config_json": str(`{ "base_url": "https://example.atlassian.net" }`)})

			if unchanged {
				t.Fatal("the plan is the state, though the slug differs")
			}
			if len(replaces) != 1 || !strings.Contains(replaces[0], "slug") {
				t.Errorf("the plan replaces for %v, want for the slug", replaces)
			}
			if !planned["slug"].Equal(slug) {
				t.Errorf("planned slug = %s, want %s", planned["slug"], slug)
			}
		})
	}
}

// Another change next to the same settings in another spelling: the update is planned, and the
// settings keep the state's text, so the apply doesn't save them again.
func TestMarketplaceInstallation_PlanOfAnotherChangeKeepsTheSameSettingsAsTheyAre(t *testing.T) {
	const stored = `{"base_url":"https://example.atlassian.net"}`

	planned, unchanged := planInstallation(t, installedState(true, str(stored)), map[string]tftypes.Value{
		"slug": str("jira-sync"), "enabled": tftypes.NewValue(tftypes.Bool, false), "config_json": str(`{ "base_url": "https://example.atlassian.net" }`),
	})

	if unchanged {
		t.Fatal("the plan is the state, though enabled differs")
	}
	var enabled bool
	if err := planned["enabled"].As(&enabled); err != nil || enabled {
		t.Errorf("planned enabled = %s (%v), want false", planned["enabled"], err)
	}
	if got := text(t, planned["config_json"]); got != stored {
		t.Errorf("planned config_json = %s, want the state's %s", got, stored)
	}
	if planned["updated_at"].IsKnown() {
		t.Errorf("updated_at is planned as %s, though the update changes it", planned["updated_at"])
	}
}

// A value the configuration sets that isn't known until the apply, such as settings built from
// another resource, is a change to come. Only the attributes the configuration leaves out may be
// "known after apply" in a plan that changes nothing.
func TestMarketplaceInstallation_PlanOfAValueNotKnownYetIsAChange(t *testing.T) {
	notKnown := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	cases := map[string]map[string]tftypes.Value{
		"settings":              {"slug": str("jira-sync"), "config_json": notKnown},
		"enabled":               {"slug": str("jira-sync"), "enabled": tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue), "config_json": str(`{"a":1}`)},
		"settings, none before": {"slug": str("jira-sync"), "config_json": notKnown},
	}
	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			stateJSON := str(`{"a":1}`)
			if name == "settings, none before" {
				stateJSON = tftypes.NewValue(tftypes.String, nil)
			}
			planned, unchanged := planInstallation(t, installedState(true, stateJSON), config)

			if unchanged {
				t.Fatal("the plan is the state, though the configuration has a value that isn't known yet")
			}
			for attribute, value := range config {
				if !value.IsKnown() && planned[attribute].IsKnown() {
					t.Errorf("planned %s = %s, want it known after apply", attribute, planned[attribute])
				}
			}
		})
	}
}

// A configuration without config_json leaves the settings alone. The state can hold some all the
// same: an import took them, or config_json was taken out of the configuration. The plan keeps
// them. Planned as null they showed as "(sensitive value) -> null", as if the apply would clear
// the addon's settings, and the apply sends nothing (found with the Terraform CLI, W5.5).
func TestMarketplaceInstallation_PlanWithoutSettingsInTheConfigurationLeavesThemAlone(t *testing.T) {
	const stored = `{"base_url":"https://example.atlassian.net"}`

	t.Run("an imported installation, or settings taken out", func(t *testing.T) {
		planned, unchanged := planInstallation(t, installedState(true, str(stored)), map[string]tftypes.Value{"slug": str("jira-sync")})
		if !unchanged {
			t.Errorf("the plan differs from the state: config_json %s", planned["config_json"])
		}
	})
	t.Run("next to another change", func(t *testing.T) {
		planned, unchanged := planInstallation(t, installedState(true, str(stored)),
			map[string]tftypes.Value{"slug": str("jira-sync"), "enabled": tftypes.NewValue(tftypes.Bool, false)})
		if unchanged || text(t, planned["config_json"]) != stored {
			t.Errorf("planned config_json = %s, unchanged %v; want the state's and an update", planned["config_json"], unchanged)
		}
	})
	t.Run("a create", func(t *testing.T) {
		planned, _ := planInstallation(t, nil, map[string]tftypes.Value{"slug": str("jira-sync")})
		if !planned["config_json"].IsKnown() || !planned["config_json"].IsNull() {
			t.Errorf("planned config_json = %s, want none, and not \"known after apply\"", planned["config_json"])
		}
	})
	t.Run("another change, with none in the state", func(t *testing.T) {
		planned, unchanged := planInstallation(t, installedState(true, tftypes.NewValue(tftypes.String, nil)),
			map[string]tftypes.Value{"slug": str("jira-sync"), "enabled": tftypes.NewValue(tftypes.Bool, false)})
		if unchanged || !planned["config_json"].IsKnown() || !planned["config_json"].IsNull() {
			t.Errorf("planned config_json = %s, unchanged %v; want none and an update", planned["config_json"], unchanged)
		}
	})
}

// What the configuration says wins where it differs: an installation that someone disabled is
// planned enabled again, and a create plans what it is given.
func TestMarketplaceInstallation_PlanFollowsTheConfiguration(t *testing.T) {
	t.Run("disabled outside Terraform", func(t *testing.T) {
		planned, unchanged := planInstallation(t, installedState(false, str(`{"a":1}`)),
			map[string]tftypes.Value{"slug": str("jira-sync"), "config_json": str(`{ "a": 1 }`)})
		var enabled bool
		if err := planned["enabled"].As(&enabled); err != nil || !enabled || unchanged {
			t.Errorf("planned enabled = %s (%v), unchanged %v; want true and an update", planned["enabled"], err, unchanged)
		}
	})
	t.Run("a state without settings", func(t *testing.T) {
		planned, unchanged := planInstallation(t, installedState(true, tftypes.NewValue(tftypes.String, nil)),
			map[string]tftypes.Value{"slug": str("jira-sync"), "config_json": str(`{"a":1}`)})
		if unchanged || text(t, planned["config_json"]) != `{"a":1}` {
			t.Errorf("planned config_json = %s, unchanged %v; want the configuration's and an update", planned["config_json"], unchanged)
		}
	})
	t.Run("a create", func(t *testing.T) {
		planned, _ := planInstallation(t, nil, map[string]tftypes.Value{"slug": str("jira-sync"), "config_json": str(`{ "a": 1 }`)})
		if text(t, planned["config_json"]) != `{ "a": 1 }` || planned["id"].IsKnown() {
			t.Errorf("planned config_json = %s, id %s; want the configuration's text and an id known after apply", planned["config_json"], planned["id"])
		}
	})
	t.Run("a destroy", func(t *testing.T) {
		planned, unchanged := planInstallation(t, installedState(true, str(`{"a":1}`)), nil)
		if planned != nil || unchanged {
			t.Errorf("the plan of a destroy is %v, want nothing left", planned)
		}
	})
	t.Run("nothing differs and no settings", func(t *testing.T) {
		_, unchanged := planInstallation(t, installedState(true, tftypes.NewValue(tftypes.String, nil)), map[string]tftypes.Value{"slug": str("jira-sync")})
		if !unchanged {
			t.Error("the plan differs from the state, though the configuration says what the state holds")
		}
	})
}
