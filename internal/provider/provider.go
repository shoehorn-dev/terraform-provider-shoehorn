package provider

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/datasources"
	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/resources"
)

var _ provider.Provider = &ShoehornProvider{}

// ShoehornProvider defines the provider implementation.
type ShoehornProvider struct {
	version string
}

// ShoehornProviderModel describes the provider data model.
type ShoehornProviderModel struct {
	Host    types.String `tfsdk:"host"`
	APIKey  types.String `tfsdk:"api_key"`
	Timeout types.Int64  `tfsdk:"timeout"`
}

// New returns a function that creates the provider.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &ShoehornProvider{
			version: version,
		}
	}
}

func (p *ShoehornProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "shoehorn"
	resp.Version = p.version
}

func (p *ShoehornProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Terraform provider for configuring Shoehorn Internal Developer Portal resources.",
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				Description: "The Shoehorn API host URL. Can also be set with the SHOEHORN_HOST environment variable, or the CLI's SHOEHORN_SERVER.",
				Optional:    true,
			},
			"api_key": schema.StringAttribute{
				Description: "The Shoehorn API key for authentication. Can also be set with the SHOEHORN_API_KEY environment variable, or the CLI's SHOEHORN_TOKEN together with SHOEHORN_SERVER.",
				Optional:    true,
				Sensitive:   true,
			},
			"timeout": schema.Int64Attribute{
				Description: "HTTP request timeout in seconds. Defaults to 30.",
				Optional:    true,
			},
		},
	}
}

func (p *ShoehornProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config ShoehornProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A value that only exists after apply (a key derived from a secret this
	// run creates) is unknown here. It is not missing: let planning go on with
	// a client that refuses to call the API. Terraform configures the provider
	// again with the real values before it applies anything.
	if config.Host.IsUnknown() || config.APIKey.IsUnknown() {
		reason := "host or api_key depends on a value that is not known until apply"
		tflog.Info(ctx, "deferring Shoehorn provider configuration", map[string]any{
			"reason":          reason,
			"host_unknown":    config.Host.IsUnknown(),
			"api_key_unknown": config.APIKey.IsUnknown(),
		})
		c := client.NewDeferredClient(reason + "; nothing can be read from Shoehorn until then, so a data source, an import or the refresh of an existing resource fails during planning. Apply the resource that produces the value first, for example with `terraform apply -target=<resource>`, or set the value directly.")
		resp.DataSourceData = c
		resp.ResourceData = c
		return
	}

	// Resolve host
	host := hostFromEnv()
	if !config.Host.IsNull() {
		host = config.Host.ValueString()
	}
	if host == "" {
		resp.Diagnostics.AddError(
			"Missing Host",
			"The provider requires a host to be set. Set the 'host' attribute or the SHOEHORN_HOST or SHOEHORN_SERVER environment variable.",
		)
	}

	// Resolve API key
	apiKey := apiKeyFromEnv(host)
	if !config.APIKey.IsNull() {
		apiKey = config.APIKey.ValueString()
	}
	if apiKey == "" {
		resp.Diagnostics.AddError(
			"Missing API Key",
			"The provider requires an API key. Set the 'api_key' attribute or the SHOEHORN_API_KEY environment variable. SHOEHORN_TOKEN is only used for the server in SHOEHORN_SERVER.",
		)
	}

	if resp.Diagnostics.HasError() {
		return
	}

	// Resolve timeout
	timeout := 30 * time.Second
	if !config.Timeout.IsNull() {
		timeout = time.Duration(config.Timeout.ValueInt64()) * time.Second
	}

	hostSource := "environment variable"
	if !config.Host.IsNull() {
		hostSource = "configuration"
	}
	apiKeySource := "environment variable"
	if !config.APIKey.IsNull() {
		apiKeySource = "configuration"
	}
	tflog.Info(ctx, "configuring Shoehorn provider", map[string]any{
		"host":           host,
		"host_source":    hostSource,
		"api_key_source": apiKeySource,
		"timeout":        timeout.String(),
		"version":        p.version,
	})

	// Create client
	c := client.NewClient(host, apiKey, timeout)

	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *ShoehornProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		resources.NewTeamResource,
		resources.NewDepartmentResource,
		resources.NewTeamPlacementResource,
		resources.NewOrganizationResource,
		resources.NewEntityResource,
		resources.NewFeatureFlagResource,
		resources.NewTenantSettingsResource,
		resources.NewAPIKeyResource,
		resources.NewUserRoleResource,
		resources.NewIntegrationResource,
		resources.NewK8sAgentResource,
		resources.NewPlatformPolicyResource,
		resources.NewGroupRoleMappingResource,
		resources.NewForgeMoldResource,
		resources.NewForgeApprovalPolicyResource,
		resources.NewMarketplaceInstallationResource,
		resources.NewAddonSecretResource,
		resources.NewGovernanceActionResource,
		resources.NewNotificationSubscriptionResource,
	}
}

func (p *ShoehornProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		datasources.NewEntitiesDataSource,
		datasources.NewTeamsDataSource,
		datasources.NewFeatureFlagsDataSource,
		datasources.NewIntegrationsDataSource,
		datasources.NewAPIKeysDataSource,
		datasources.NewK8sAgentsDataSource,
		datasources.NewPlatformPoliciesDataSource,
		datasources.NewUsersDataSource,
		datasources.NewGroupsDataSource,
		datasources.NewForgeMoldsDataSource,
		datasources.NewMarketplaceItemsDataSource,
		datasources.NewGitOpsResourcesDataSource,
		datasources.NewGovernanceActionsDataSource,
	}
}

// hostFromEnv reads the provider's own variable, or else the CLI's.
func hostFromEnv() string {
	if host := os.Getenv("SHOEHORN_HOST"); host != "" {
		return host
	}
	return os.Getenv("SHOEHORN_SERVER")
}

// apiKeyFromEnv reads the provider's own variable, or else the CLI's. As in the CLI, SHOEHORN_TOKEN
// belongs to the server in SHOEHORN_SERVER and goes to no other.
func apiKeyFromEnv(host string) string {
	if key := os.Getenv("SHOEHORN_API_KEY"); key != "" {
		return key
	}
	server := strings.TrimRight(os.Getenv("SHOEHORN_SERVER"), "/")
	if server == "" || server != strings.TrimRight(host, "/") {
		return ""
	}
	return os.Getenv("SHOEHORN_TOKEN")
}
