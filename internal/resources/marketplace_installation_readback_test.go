package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"math/rand"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// config_json is read back (SDK-095). A change to an addon's settings made in the web app or with
// the CLI showed no difference in a plan, and an imported installation had no settings in the
// state, so the first apply after an import saved them again and loaded the addon again.

// The same settings keep the text the user wrote, however Shoehorn orders or spaces its copy.
func TestMarketplaceInstallationResource_ReadKeepsTheTextOfSettingsThatAreTheSame(t *testing.T) {
	f := &fakeMarketplace{enabled: true, storedStatus: "running", config: map[string]any{"max_results": 25, "base_url": "https://example.atlassian.net", "labels": []any{"a", "b"}}}
	const written = `{ "base_url": "https://example.atlassian.net", "labels": ["a", "b"], "max_results": 25 }`

	resp := readInstallation(t, f, storedInstallation(true, written))

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if got := modelOf(t, resp.State).ConfigJSON.ValueString(); got != written {
		t.Errorf("config_json after the read = %s, want it as it was written", got)
	}
}

// Settings that someone changed outside Terraform go into the state as Shoehorn has them, so the
// next plan shows the change back to what the configuration says.
func TestMarketplaceInstallationResource_ReadTakesSettingsThatWereChangedElsewhere(t *testing.T) {
	cases := []struct {
		name   string
		stored map[string]any
		want   string
	}{
		{"a value", map[string]any{"base_url": "https://changed.example.com"}, `{"base_url":"https://changed.example.com"}`},
		{"one more key", map[string]any{"base_url": "https://example.atlassian.net", "mode": "full"}, `{"base_url":"https://example.atlassian.net","mode":"full"}`},
		{"a key gone", map[string]any{}, `{}`},
		{"another type", map[string]any{"base_url": 5}, `{"base_url":5}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeMarketplace{enabled: true, storedStatus: "running", config: tc.stored}

			resp := readInstallation(t, f, storedInstallation(true, `{"base_url":"https://example.atlassian.net"}`))

			if resp.Diagnostics.HasError() {
				t.Fatalf("diagnostics: %v", resp.Diagnostics)
			}
			if got := modelOf(t, resp.State).ConfigJSON.ValueString(); got != tc.want {
				t.Errorf("config_json after the read = %s, want Shoehorn's %s", got, tc.want)
			}
		})
	}
}

// Shoehorn leaves the settings out for a key that may read addons and not manage them. Nothing
// can be compared then, and the state stays as it is: taking "nothing" for "no settings" would
// plan a save at every refresh.
func TestMarketplaceInstallationResource_ReadLeavesSettingsAloneWhenShoehornDoesNotSay(t *testing.T) {
	f := &fakeMarketplace{enabled: true, storedStatus: "running", config: map[string]any{"base_url": "https://changed.example.com"}, hidesConfig: true}

	resp := readInstallation(t, f, storedInstallation(true, `{"base_url":"https://example.atlassian.net"}`))

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if got := modelOf(t, resp.State).ConfigJSON.ValueString(); got != `{"base_url":"https://example.atlassian.net"}` {
		t.Errorf("config_json after the read = %s, want it untouched", got)
	}
}

// A resource without config_json stays without: whoever sets the settings elsewhere doesn't want
// them in the Terraform state.
func TestMarketplaceInstallationResource_ReadPullsNoSettingsIntoAResourceWithout(t *testing.T) {
	f := &fakeMarketplace{enabled: true, storedStatus: "running", config: map[string]any{"base_url": "https://example.atlassian.net"}}

	resp := readInstallation(t, f, storedInstallation(true, ""))

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if got := modelOf(t, resp.State).ConfigJSON; !got.IsNull() {
		t.Errorf("config_json after the read = %s, want none", got)
	}
}

// Settings decoded from JSON always encode again. If they ever didn't, there is nothing to
// compare with, and the state stays as it is: an empty text in its place would plan a change.
func TestConfigAfterRead_SettingsThatCannotBeWrittenLeaveTheStateAlone(t *testing.T) {
	held := types.StringValue(`{"base_url":"https://example.atlassian.net"}`)
	unwritable := map[string]interface{}{"base_url": make(chan int)}

	if got := configAfterRead(held, unwritable, false); !got.Equal(held) {
		t.Errorf("config_json = %s, want it untouched", got)
	}
	if got := configAfterRead(types.StringNull(), unwritable, true); !got.IsNull() {
		t.Errorf("config_json after an import = %s, want none", got)
	}
}

// A number keeps its digits everywhere. Read as a float64, a long number is rounded, such as an id
// of 16 digits or more:
// two ids next to each other then counted as the same settings, an edit from one to the other
// planned nothing, and the rounded one went to Shoehorn and into the state (review of W5.5, R-1).
const (
	bigID      = "1234567890123456789"
	nextBigID  = "1234567890123456788"
	hugeID     = "123456789012345678901234567890"
	nextHugeID = "123456789012345678901234567891"
)

func TestSameJSON_ComparesNumbersByValueAndKeepsEveryDigit(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		same bool
	}{
		{"25 and 25.0", `{"n":25}`, `{"n":25.0}`, true},
		{"25 and 2.5e1", `{"n":25}`, `{"n":2.5e1}`, true},
		{"100 and 1E2", `{"n":100}`, `{"n":1E2}`, true},
		{"0.5 and 0.50 and 5e-1", `[0.5,0.5]`, `[0.50,5e-1]`, true},
		{"zero in four spellings", `[0,0,0,0]`, `[-0,0.0,0e5,-0.00]`, true},
		{"a negative and itself", `{"n":-12.50}`, `{"n":-1.25e1}`, true},
		{"a negative and its positive", `{"n":-25}`, `{"n":25}`, false},
		{"two ids next to each other", `{"guild":` + bigID + `}`, `{"guild":` + nextBigID + `}`, false},
		{"an id and itself with .0", `{"guild":` + bigID + `}`, `{"guild":` + bigID + `.0}`, true},
		{"two ids past any integer type", `{"guild":` + hugeID + `}`, `{"guild":` + nextHugeID + `}`, false},
		{"two fractions past a float", `{"n":0.12345678901234567891}`, `{"n":0.12345678901234567892}`, false},
		{"powers past a float", `{"n":1e400}`, `{"n":1e401}`, false},
		{"the same power past a float", `{"n":1e400}`, `{"n":10e399}`, true},
		{"an exponent past any integer type, the same text", `{"n":1e99999999999999999999}`, `{"n":1e99999999999999999999}`, true},
		{"an exponent past any integer type, other text", `{"n":1e99999999999999999999}`, `{"n":10e99999999999999999998}`, false},
		{"a number and the same digits as text", `{"n":25}`, `{"n":"25"}`, false},
		{"a number in a list in an object", `{"a":[{"n":` + bigID + `}]}`, `{"a":[{"n":` + nextBigID + `}]}`, false},
		{"text after the value", `{"n":1}`, `{"n":1} {"n":1}`, false},
		{"an exponent past any integer type and one", `{"n":1e99999999999999999999}`, `{"n":1}`, false},
		{"zero with a power past any integer type", `[0e99999999999999999999, -0.00e-99999999999999999999]`, `[0, 0]`, true},
		{"powers at the two ends of an integer", `{"n":0.5e-9223372036854775808}`, `{"n":5e9223372036854775807}`, false},
		{"powers at the two ends of an integer, the other way", `{"n":10e9223372036854775807}`, `{"n":1e-9223372036854775808}`, false},
		{"a power past what is compared, the same text", `{"n":1e2000000}`, `{"n":1e2000000}`, true},
		{"a power past what is compared, another spelling", `{"n":1e2000000}`, `{"n":10e1999999}`, false},
		{"the largest power that is compared", `{"n":1e1000000}`, `{"n":10e999999}`, true},
		{"the smallest power that is compared", `{"n":1e-1000000}`, `{"n":0.1e-999999}`, true},
		{"a small power past what is compared, another spelling", `{"n":1e-2000000}`, `{"n":10e-2000001}`, false},
		{"zero and the text 0", `{"n":0}`, `{"n":"0"}`, false},
		{"zero and an empty text", `[0]`, `[""]`, false},
		{"zero and null", `[0]`, `[null]`, false},
		{"zero and false", `[0]`, `[false]`, false},
		{"one more key", `{"a":1}`, `{"a":1,"b":null}`, false},
		{"the same number of keys, other names", `{"a":1}`, `{"b":1}`, false},
		{"something that is no JSON after the value", `{"n":1}`, `{"n":1} x`, false},
		{"a longer list", `[1]`, `[1,2]`, false},
		{"a list in another order", `[1,2]`, `[2,1]`, false},
		{"an object and a list", `{}`, `[]`, false},
		{"true and false", `[true]`, `[false]`, false},
		{"text that isn't JSON, and null", `not json`, `null`, false},
		{"two texts that aren't JSON", `not json`, `not json`, false},
		{"nested the same, keys in another order", `{"a":{"x":[1,{"y":null}],"z":"t"}}`, `{"a":{"z":"t","x":[1.0,{"y":null}]}}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameJSON(tc.a, tc.b); got != tc.same {
				t.Errorf("sameJSON(%s, %s) = %v, want %v", tc.a, tc.b, got, tc.same)
			}
			if got := sameJSON(tc.b, tc.a); got != tc.same {
				t.Errorf("sameJSON(%s, %s) = %v, want %v", tc.b, tc.a, got, tc.same)
			}
		})
	}
}

// A number out of range is refused where a config_json is checked, which is at plan and before
// anything is installed: the save would fail after the install. Two ranges count. A number past a
// float was always refused, because it couldn't be read as one (review of W5.5, S-1). And
// Shoehorn's database keeps 16383 digits after the decimal point, as they are written: sent as a
// rounded float such a number was saved, and sent as written it is not (T-1). The message doesn't
// repeat the number: config_json is sensitive.
func TestConfigObject_RefusesANumberOutOfRange(t *testing.T) {
	refused := map[string]string{
		"past a float":                         `{"n":1e400}`,
		"past a float, negative":               `{"n":-1e400}`,
		"just past a float":                    `{"n":1.7976931348623159e308}`,
		"past a float, in a list in an object": `{"a":[{"n":1e200000}]}`,
		"past a float, three levels down":      `{"a":{"b":[1,2,-1e999]}}`,
		"one digit too many after the point":   `{"n":1e-16384}`,
		"the same value, written with .0":      `{"n":1.0e-16383}`,
		"far too many digits after the point":  `{"n":1e-20000}`,
		"a long fraction":                      `{"n":0.` + strings.Repeat("3", 16384) + `}`,
		"a long fraction in a list":            `{"a":[0.` + strings.Repeat("3", 16384) + `]}`,
		"a power no integer holds, negative":   `{"n":1e-99999999999999999999}`,
		"zero with a power no integer holds":   `{"n":0e99999999999999999999}`,
		"zero with a power past the bound":     `{"n":0e-2000000}`,
		// At the smallest integer the count of decimal places wraps round, so the power has its
		// own lower bound, before anything is calculated with it (review of W5.5, U-1).
		"the smallest power an integer holds":           `{"n":1e-9223372036854775808}`,
		"zero with the smallest power":                  `{"n":0e-9223372036854775808}`,
		"a fraction with the smallest power":            `{"n":1.5e-9223372036854775808}`,
		"one above the smallest power an integer holds": `{"n":1e-9223372036854775807}`,
		"zero with a power just past the bound":         `{"n":0e1000001}`,
	}
	for name, text := range refused {
		config, problem := configObject(text)
		if config != nil || !strings.Contains(problem, "out of range") {
			t.Errorf("%s: configObject = %v, %.80q; want it refused as out of range", name, config != nil, problem)
		}
		if strings.ContainsAny(problem, "0123456789") && !strings.Contains(problem, "16383") {
			t.Errorf("%s: the problem repeats digits of the number: %q", name, problem)
		}
	}
	accepted := map[string]string{
		"the largest float":                     `{"n":1.7976931348623157e308}`,
		"a large power":                         `{"n":1e308}`,
		"as many digits after the point as fit": `{"n":1e-16383}`,
		"a fraction as long as fits":            `{"n":0.` + strings.Repeat("3", 16383) + `}`,
		"smaller than any float":                `{"n":1e-400}`,
		"a long id":                             `{"n":` + bigID + `}`,
		"a fraction past a float's digits":      `{"n":0.12345678901234567891}`,
		"a fraction and a power":                `{"a":[{"n":-2.5e10}]}`,
		"a fraction that a power takes away":    `{"n":123.456e2}`,
		"zero with a large power":               `{"n":0e1000000}`,
	}
	for name, text := range accepted {
		if config, problem := configObject(text); config == nil || problem != "" {
			t.Errorf("%s: configObject refuses it: %q", name, problem)
		}
	}
}

// Whatever the whole number: it is the same as itself spelled with a fraction of zeros or as a
// power of ten, and it is not the same as the number after it.
func TestSameJSON_AnyWholeNumberIsItselfAndNotItsNeighbour(t *testing.T) {
	random := rand.New(rand.NewSource(20261227))
	for round := 0; round < 500; round++ {
		digits := make([]byte, 1+random.Intn(40))
		for i := range digits {
			digits[i] = byte('0' + random.Intn(10))
		}
		digits[0] = byte('1' + random.Intn(9))
		number, ok := new(big.Int).SetString(string(digits), 10)
		if !ok {
			t.Fatalf("round %d: %s isn't a number", round, digits)
		}
		zeros := random.Intn(4)
		spellings := []string{
			number.String() + "." + strings.Repeat("0", 1+zeros),
			number.String() + strings.Repeat("0", zeros) + "e-" + fmt.Sprint(zeros),
			number.String() + "E+0",
		}
		for _, spelling := range spellings {
			if !sameJSON(`{"n":`+number.String()+`}`, `{"n":`+spelling+`}`) {
				t.Fatalf("round %d: %s and %s count as different", round, number, spelling)
			}
		}
		neighbour := new(big.Int).Add(number, big.NewInt(1))
		if sameJSON(`{"n":`+number.String()+`}`, `{"n":`+neighbour.String()+`}`) {
			t.Fatalf("round %d: %s and %s count as the same", round, number, neighbour)
		}
	}
}

// The digits survive the read, the import and the save.
func TestMarketplaceInstallationResource_ANumberKeepsItsDigits(t *testing.T) {
	stored := func(id string) map[string]any { return map[string]any{"guild": json.Number(id)} }

	t.Run("a read sees that the neighbour is stored", func(t *testing.T) {
		f := &fakeMarketplace{enabled: true, storedStatus: "running", config: stored(nextBigID)}
		resp := readInstallation(t, f, storedInstallation(true, `{"guild":`+bigID+`}`))
		if resp.Diagnostics.HasError() {
			t.Fatalf("diagnostics: %v", resp.Diagnostics)
		}
		if got := modelOf(t, resp.State).ConfigJSON.ValueString(); got != `{"guild":`+nextBigID+`}` {
			t.Errorf("config_json after the read = %s, want Shoehorn's %s", got, nextBigID)
		}
	})
	t.Run("an import takes every digit", func(t *testing.T) {
		got := importInstallation(t, &fakeMarketplace{enabled: true, storedStatus: "running", config: stored(bigID)})
		if got.ConfigJSON.ValueString() != `{"guild":`+bigID+`}` {
			t.Errorf("config_json after an import = %s, want %s in it", got.ConfigJSON, bigID)
		}
	})
	t.Run("a create sends every digit", func(t *testing.T) {
		f := &fakeMarketplace{configBody: `{"loaded":true}`, storedStatus: "running"}
		resp, _ := createInstallation(t, f, installationWith(true, `{"guild":`+bigID+`}`))
		if resp.Diagnostics.HasError() || !strings.Contains(f.configSent, bigID) {
			t.Errorf("diagnostics %v; the save sent %s, want %s in it", resp.Diagnostics, f.configSent, bigID)
		}
	})
	t.Run("an update sends every digit", func(t *testing.T) {
		f := &fakeMarketplace{enabled: true, configBody: `{"loaded":true}`, storedStatus: "running"}
		resp, _ := updateInstallation(t, f, storedInstallation(true, `{"guild":`+bigID+`}`), storedInstallation(true, `{"guild":`+nextBigID+`}`))
		if resp.Diagnostics.HasError() || !strings.Contains(f.configSent, nextBigID) {
			t.Errorf("diagnostics %v; the save sent %s, want %s in it", resp.Diagnostics, f.configSent, nextBigID)
		}
	})
}

// importInstallation imports jira-sync and runs the read that follows an import.
func importInstallation(t *testing.T, f *fakeMarketplace) MarketplaceInstallationResourceModel {
	t.Helper()
	r := &MarketplaceInstallationResource{client: f.client(t)}
	ctx := context.Background()
	imported := &resource.ImportStateResponse{State: emptyState(t, r)}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "jira-sync"}, imported)
	if imported.Diagnostics.HasError() {
		t.Fatalf("the import: %v", imported.Diagnostics)
	}
	read := &resource.ReadResponse{State: imported.State}
	r.Read(ctx, resource.ReadRequest{State: imported.State}, read)
	if read.Diagnostics.HasError() {
		t.Fatalf("the read after the import: %v", read.Diagnostics)
	}
	return modelOf(t, read.State)
}

// The read after an import takes the stored settings, so the first plan compares the
// configuration with what is there.
func TestMarketplaceInstallationResource_ImportTakesTheStoredSettings(t *testing.T) {
	stored := map[string]any{"base_url": "https://example.atlassian.net", "max_results": 25}

	got := importInstallation(t, &fakeMarketplace{enabled: true, storedStatus: "running", config: stored})
	if got.ConfigJSON.ValueString() != `{"base_url":"https://example.atlassian.net","max_results":25}` {
		t.Errorf("config_json after an import = %s, want the stored settings", got.ConfigJSON)
	}

	// A read after that one is an ordinary read: the same settings keep their text.
	f := &fakeMarketplace{enabled: true, storedStatus: "running", config: stored}
	again := readInstallation(t, f, got)
	if after := modelOf(t, again.State).ConfigJSON.ValueString(); after != got.ConfigJSON.ValueString() {
		t.Errorf("config_json after the next read = %s, want %s", after, got.ConfigJSON.ValueString())
	}
}

// An addon without settings is imported with empty settings, not with none: a configuration that
// says jsonencode({}) then plans nothing, where a null in the state planned a save of {} that
// loaded the addon again. Only when Shoehorn doesn't say is there nothing to take.
func TestMarketplaceInstallationResource_ImportOfAnAddonWithoutSettings(t *testing.T) {
	stored := importInstallation(t, &fakeMarketplace{enabled: true, storedStatus: "running", config: map[string]any{}})
	if stored.ConfigJSON.ValueString() != `{}` || stored.ConfigJSON.IsNull() {
		t.Errorf("config_json after an import of an addon with no settings = %s, want {}", stored.ConfigJSON)
	}
	if planned := planConfig(t, types.StringValue(`{ }`), stored.ConfigJSON); !planned.Equal(stored.ConfigJSON) {
		t.Errorf("empty settings in the configuration plan %s against the imported %s", planned, stored.ConfigJSON)
	}

	notTold := map[string]*fakeMarketplace{
		"Shoehorn doesn't say":     {enabled: true, storedStatus: "running", config: map[string]any{"base_url": "https://example.atlassian.net"}, hidesConfig: true},
		"an answer without config": {enabled: true, storedStatus: "running"},
	}
	for name, f := range notTold {
		t.Run(name, func(t *testing.T) {
			if got := importInstallation(t, f).ConfigJSON; !got.IsNull() {
				t.Errorf("config_json after an import = %s, want none", got)
			}
		})
	}
}

// planConfig runs config_json's plan modifiers for a configuration value against a state value.
func planConfig(t *testing.T, config, state types.String) types.String {
	t.Helper()
	r := &MarketplaceInstallationResource{}
	attribute, ok := schemaOf(t, r).Attributes["config_json"].(schema.StringAttribute)
	if !ok {
		t.Fatal("config_json isn't a string attribute")
	}
	if len(attribute.PlanModifiers) == 0 {
		t.Fatal("config_json has no plan modifier: a plan would compare its text and not its JSON")
	}
	planned := config
	for _, modifier := range attribute.PlanModifiers {
		resp := &planmodifier.StringResponse{PlanValue: planned}
		modifier.PlanModifyString(context.Background(), planmodifier.StringRequest{
			Path: path.Root("config_json"), ConfigValue: config, StateValue: state, PlanValue: planned,
		}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("diagnostics: %v", resp.Diagnostics)
		}
		planned = resp.PlanValue
	}
	return planned
}

// A plan compares as JSON. The same settings in another order or spacing plan no change: the
// state's text is kept, and nothing is saved. A configuration that leaves config_json out leaves
// the settings alone, so the plan keeps what the state holds: a plan that showed them going to
// null read as if the apply would clear them, and the apply sends nothing.
func TestMarketplaceInstallationResource_PlanComparesSettingsAsJSON(t *testing.T) {
	text := types.StringValue
	cases := []struct {
		name          string
		config, state types.String
		want          types.String
	}{
		{"the same JSON, spaced and ordered differently", text(`{ "max_results": 25, "base_url": "https://a.example.com" }`), text(`{"base_url":"https://a.example.com","max_results":25}`), text(`{"base_url":"https://a.example.com","max_results":25}`)},
		{"the same text", text(`{"a":1}`), text(`{"a":1}`), text(`{"a":1}`)},
		{"another value", text(`{"a":2}`), text(`{"a":1}`), text(`{"a":2}`)},
		{"one more key", text(`{"a":1,"b":null}`), text(`{"a":1}`), text(`{"a":1,"b":null}`)},
		{"a number and the same digits as text", text(`{"a":"1"}`), text(`{"a":1}`), text(`{"a":"1"}`)},
		{"a list in another order", text(`{"a":[2,1]}`), text(`{"a":[1,2]}`), text(`{"a":[2,1]}`)},
		{"no state yet", text(`{"a":1}`), types.StringNull(), text(`{"a":1}`)},
		{"left out of the configuration, with settings in the state", types.StringNull(), text(`{"a":1}`), text(`{"a":1}`)},
		{"left out of the configuration, and none in the state", types.StringNull(), types.StringNull(), types.StringNull()},
		{"not known until apply", types.StringUnknown(), text(`{"a":1}`), types.StringUnknown()},
		{"a state that isn't JSON", text(`{"a":1}`), text(`not json`), text(`{"a":1}`)},
		{"a configuration that isn't JSON", text(`not json`), text(`{"a":1}`), text(`not json`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := planConfig(t, tc.config, tc.state); !got.Equal(tc.want) {
				t.Errorf("planned config_json = %s, want %s", got, tc.want)
			}
		})
	}
}

// After an import the state has Shoehorn's text and the configuration has the user's. With the
// same settings an update has nothing to save.
func TestMarketplaceInstallationResource_AnImportedInstallationWithTheSameSettingsSavesNothing(t *testing.T) {
	stored := map[string]any{"base_url": "https://example.atlassian.net", "max_results": 25}
	imported := importInstallation(t, &fakeMarketplace{enabled: true, storedStatus: "running", config: stored})

	planned := imported
	planned.ConfigJSON = planConfig(t, types.StringValue(`{ "max_results": 25, "base_url": "https://example.atlassian.net" }`), imported.ConfigJSON)
	if !planned.ConfigJSON.Equal(imported.ConfigJSON) {
		t.Fatalf("the plan has config_json %s against a state of %s: an apply would save the settings again", planned.ConfigJSON, imported.ConfigJSON)
	}
	f := &fakeMarketplace{enabled: true, storedStatus: "running", config: stored}
	resp, _ := updateInstallation(t, f, imported, planned)
	if resp.Diagnostics.HasError() || strings.Contains(calls(f), "PUT") {
		t.Errorf("the update: diagnostics %v, calls %s; want no settings saved", resp.Diagnostics, calls(f))
	}
}

// Whatever the settings are: written out in any key order and spacing they are the same to a
// read and to a plan, and with one value changed they are not.
func TestMarketplaceInstallationResource_SettingsAreComparedByWhatTheySay(t *testing.T) {
	random := rand.New(rand.NewSource(20261227))
	value := func() any {
		switch random.Intn(5) {
		case 0:
			return fmt.Sprintf("text-%d", random.Intn(1000))
		case 1:
			return float64(random.Intn(100000))
		case 2:
			return random.Intn(2) == 0
		case 3:
			return []any{fmt.Sprintf("item-%d", random.Intn(10)), float64(random.Intn(10))}
		default:
			return map[string]any{"inner": fmt.Sprintf("v%d", random.Intn(10))}
		}
	}
	for round := 0; round < 200; round++ {
		stored := map[string]any{}
		keys := make([]string, 1+random.Intn(6))
		for i := range keys {
			keys[i] = fmt.Sprintf("key_%d", i)
			stored[keys[i]] = value()
		}
		// The user's text: the keys in a random order, with spaces.
		random.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		parts := make([]string, len(keys))
		for i, key := range keys {
			encoded, err := json.Marshal(stored[key])
			if err != nil {
				t.Fatal(err)
			}
			parts[i] = fmt.Sprintf("%q :  %s", key, encoded)
		}
		written := "{ " + strings.Join(parts, " ,\n ") + " }"

		f := &fakeMarketplace{enabled: true, storedStatus: "running", config: stored}
		read := modelOf(t, readInstallation(t, f, storedInstallation(true, written)).State).ConfigJSON
		if read.ValueString() != written {
			t.Fatalf("round %d: a read changed %s to %s though the settings are the same", round, written, read.ValueString())
		}
		canonical, err := json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		if planned := planConfig(t, types.StringValue(written), types.StringValue(string(canonical))); planned.ValueString() != string(canonical) {
			t.Fatalf("round %d: a plan of %s against %s planned a change", round, written, canonical)
		}

		// One value changed in Shoehorn: the read takes Shoehorn's, and a plan sees the difference.
		changed := map[string]any{}
		for key, v := range stored {
			changed[key] = v
		}
		changed[keys[0]] = "changed outside Terraform"
		f = &fakeMarketplace{enabled: true, storedStatus: "running", config: changed}
		read = modelOf(t, readInstallation(t, f, storedInstallation(true, written)).State).ConfigJSON
		want, err := json.Marshal(changed)
		if err != nil {
			t.Fatal(err)
		}
		if read.ValueString() != string(want) {
			t.Fatalf("round %d: a read of changed settings gave %s, want %s", round, read.ValueString(), want)
		}
		if planned := planConfig(t, types.StringValue(written), read); planned.ValueString() != written {
			t.Fatalf("round %d: a plan against changed settings kept the state's %s", round, planned.ValueString())
		}
	}
}

// notKnownYet is a plan in which no attribute is known: every value comes from something that
// the apply has yet to make.
func notKnownYet(t *testing.T, r resource.Resource) tftypes.Value {
	t.Helper()
	objType, ok := schemaOf(t, r).Type().TerraformType(context.Background()).(tftypes.Object)
	if !ok {
		t.Fatal("the schema isn't an object")
	}
	values := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for name, typ := range objType.AttributeTypes {
		values[name] = tftypes.NewValue(typ, tftypes.UnknownValue)
	}
	return tftypes.NewValue(objType, values)
}

// emptyConfig is a configuration that sets no attribute.
func emptyConfig(t *testing.T, r resource.Resource) tftypes.Value {
	t.Helper()
	objType, ok := schemaOf(t, r).Type().TerraformType(context.Background()).(tftypes.Object)
	if !ok {
		t.Fatal("the schema isn't an object")
	}
	values := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for name, typ := range objType.AttributeTypes {
		values[name] = tftypes.NewValue(typ, nil)
	}
	return tftypes.NewValue(objType, values)
}

// The plan step reads the plan, the state and the configuration as attributes. One that can't be
// read stops the plan with an error that says which: going on would plan from part of the
// picture. The plan through the provider's server is tested in internal/provider.
func TestMarketplaceInstallationResource_ModifyPlanSaysWhatItCouldNotRead(t *testing.T) {
	r := &MarketplaceInstallationResource{}
	resourceSchema := schemaOf(t, r)
	held := storedInstallation(true, `{"a":1}`)
	good := stateOf(t, r, &held).Raw
	broken := tftypes.NewValue(tftypes.String, "not an object")

	// In each case a step that went on after the failed read would make the plan the state, and
	// the plan differs from the state. empty is a configuration that sets nothing.
	empty := emptyConfig(t, r)
	cases := []struct {
		name                string
		plan, state, config tftypes.Value
		want                string
	}{
		{"the plan", broken, good, empty, "Could not read the plan"},
		{"the state", notKnownYet(t, r), broken, empty, "Could not read the state"},
		{"the configuration", notKnownYet(t, r), good, broken, "Could not read the configuration"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := tfsdk.Plan{Schema: resourceSchema, Raw: tc.plan}
			resp := &resource.ModifyPlanResponse{Plan: plan}

			r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{
				Plan: plan, State: tfsdk.State{Schema: resourceSchema, Raw: tc.state}, Config: tfsdk.Config{Schema: resourceSchema, Raw: tc.config},
			}, resp)

			if got := diagText(resp.Diagnostics.Errors()); !strings.Contains(got, tc.want) {
				t.Errorf("diagnostics %q, want %q", got, tc.want)
			}
			if !resp.Plan.Raw.Equal(tc.plan) {
				t.Errorf("the plan was changed to %s", resp.Plan.Raw)
			}
		})
	}
}

// A create has no state to be the same as. Its plan stays as it is, also when none of its values
// is known yet: made the state, it would plan nothing where there is an installation to make.
func TestMarketplaceInstallationResource_ModifyPlanLeavesACreateAlone(t *testing.T) {
	r := &MarketplaceInstallationResource{}
	resourceSchema := schemaOf(t, r)
	plan := tfsdk.Plan{Schema: resourceSchema, Raw: notKnownYet(t, r)}
	resp := &resource.ModifyPlanResponse{Plan: plan}

	r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{Plan: plan, State: emptyState(t, r)}, resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	if !resp.Plan.Raw.Equal(plan.Raw) {
		t.Errorf("the plan of a create was changed to %s", resp.Plan.Raw)
	}
}
