# Changelog

All notable changes to the Shoehorn Terraform Provider will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **`shoehorn_addon_secret`**: set the secrets an installed addon needs, such as an API token. On Terraform 1.11 or later, `value_wo` keeps the value out of plan and state. Needs Shoehorn 0.8.0 or later and an API key with `marketplace:write`.
- The provider reads the CLI's `SHOEHORN_SERVER` and `SHOEHORN_TOKEN` when `SHOEHORN_HOST` and `SHOEHORN_API_KEY` aren't set, so one pair works for both tools.

### Changed

- **`shoehorn_marketplace_installation`**: new read-only `addon_status` and `last_sync_reason`, and a warning when an apply installs or reconfigures an addon that then doesn't load. Needs Shoehorn 0.8.0.
- **`shoehorn_marketplace_installation`**: from Shoehorn 0.8.0, `config_json` can't hold the addon's secret fields. Move them to `shoehorn_addon_secret` once Shoehorn is on 0.8.0. After that upgrade, a `config_json` that still sets one shows an update on every plan, and the apply fails with a 422.
- **`shoehorn_marketplace_installation`**: `config_json` is compared with the settings Shoehorn stores. A change made in the web app or with the CLI shows in the next plan, and the same settings in another key order or spacing plan no change.
- **`shoehorn_marketplace_installation`**: an import takes the stored settings into the state. Importing an addon whose settings match your configuration plans no change.
- **`shoehorn_marketplace_installation`**: taking `config_json` out of a configuration no longer plans a change. It never cleared the settings in Shoehorn.

### Fixed

- **`shoehorn_marketplace_installation`**: creating one with `config_json` no longer fails with an inconsistent result.
- **`shoehorn_marketplace_installation`**: `enabled = false` on a new installation now disables it.
- **`shoehorn_marketplace_installation`**: a `config_json` that isn't a JSON object is refused at plan. It used to fail the apply after the item was installed, and the next apply then replaced the installation.
- **`shoehorn_marketplace_installation`**: creating one for an item that's already installed now says how to import it.
- **`shoehorn_marketplace_installation`**: a long number in `config_json`, such as an id of 16 digits or more, is saved as written. It was rounded. If one of yours was, the next plan shows an update that corrects it.

## [0.4.0] - 2026-12-16

### Added

- **`shoehorn_department`**: manage org chart departments, their parent department and their managers. Needs Shoehorn 0.7.1 or later.
- **`shoehorn_team_placement`**: put a team in a department or under another team in the org chart, including teams synced from your identity provider. Destroying it moves the team to the top level. Needs Shoehorn 0.7.1 or later.
- **`shoehorn_gitops_resources`**: each resource has `source_path`, the path inside the source repository its app is built from. It's empty until your Shoehorn platform and agent report it.
- **`shoehorn_organization`**: set the organization name at the top of the org chart. Destroying it clears the name. Needs Shoehorn 0.7.1 or later.

### Changed

- **`shoehorn_forge_mold`**: use an admin-managed API key. From Shoehorn 0.7.1, a personal access token on Forge does only what its owner's roles allow, so it can create a mold and then be refused when publishing it, and it can't delete a mold.
- **`shoehorn_forge_mold`**: `schema_json` is required. Shoehorn refuses a mold without an input schema, so a configuration without it could never apply. If you imported a mold and left `schema_json` out, add it before upgrading. The example now includes one.

### Fixed

- **`shoehorn_gitops_resources`**: `total` was always 0, and only the first 50 resources came back. The data source now reads every page, and `total` is the number of resources returned.
- **`shoehorn_governance_actions`**: only the first 50 actions came back. The data source now reads every page.
- **`shoehorn_team`**: changing a member's role in `members` never applied. The apply reported success, the role stayed the same, and the next plan showed the change again. It now applies, which needs Shoehorn 0.7.1 or later. On an older Shoehorn the apply fails and says what to do instead.
- **`shoehorn_team`**: a team whose managers were changed in Shoehorn showed a `metadata` diff on every plan, and applying it could undo the change. The provider no longer reads `manager_user_ids` back from Shoehorn. From Shoehorn 0.7.1, Shoehorn ignores changes to it in `metadata`, and the provider warns when your configuration tries.
- **Provider**: an `api_key` or `host` that comes from a resource created in the same apply no longer fails the plan with "Missing API Key". Planning goes on, and the provider connects once the value exists. This is what the Kubernetes module's single-apply install with a bootstrap key needs.
- **`shoehorn_notification_subscription`**: a subscription with one channel block failed validation, asking for the other channels' settings ("Must set a configuration value for the slack.mode attribute"). Each channel now checks only its own block, and a block that doesn't match `channel_type` is refused with a clear message.
- **`shoehorn_forge_approval_policy`**: every create failed, because Shoehorn needs to know what a policy applies to and the resource had no argument for it. Set `actions`, `mold_slugs`, or both. A policy with neither now fails at plan, and so does an empty list. Reading a policy back failed too, on the format of its timestamps. An update now keeps the policy's priority, auto-approve time and the conditions Terraform has no argument for.

### Security

- **Provider**: built with Go 1.27.5 (was 1.27.4) and golang.org/x/net 0.64.0, which fix four Go vulnerabilities reachable from the provider, in `net/http`, `encoding/json` and host-name (IDNA) handling.

## [0.3.0] - 2026-11-27

### Added

- **`shoehorn_tenant_settings`**: `security.infrastructure_owner_team` picks the team that owns your cluster infrastructure. It sees infrastructure CVE findings under "My team" and gets Kubernetes upgrade and infrastructure update notifications.
- **`shoehorn_tenant_settings`**: `logo_url_dark` sets a separate header logo for dark theme. Dark theme falls back to `logo_url` when it's unset. `platform_name_color_light` and `platform_name_color_dark` set the color of the platform name in each theme.
- **Docs**: every resource and data source now has a docs page and an example. The `shoehorn_forge_approval_policy` docs say it needs an admin API key with the `forge:admin` scope, which personal access tokens can't hold.

### Changed

- **`shoehorn_platform_policy`**: only the two policies you can change, `governance-auto-actions` and `api-key-expiration`, are accepted. A protection that's always on, like `audit-logging`, or one Shoehorn 0.7.0 removed, now fails at plan and says why. Remove those from your configuration before upgrading.

### Fixed

- **`shoehorn_user_role`**: removing a role failed with "not found", and Shoehorn turned down every new assignment. Both work against Shoehorn 0.7.0.
- **`shoehorn_api_key`**: the example asked for `entities:read`, which isn't a scope, so copying it failed. It now uses `catalog:read`, and the `scopes` docs list the valid scopes and explain that a key can only grant scopes its creator holds.
- **`shoehorn_notification_subscription`**: the examples used event types that never fire. They now use `security.cve`, `k8s.workload.unhealthy` and `k8s.workload.oom_kill`.
- **API errors**: when Shoehorn rejects a value, the error now names the field and the reason, for example `appearance.platform_name_color_light: must be a hex color, a named CSS color, or an rgb()/rgba()/hsl()/hsla() value`. It used to say only "Request validation failed".
- **`shoehorn_api_key`**: the documented example used `expires_in = "90d"`, which the resource never accepted, so copying it failed at `terraform validate`. The example and the resource docs now use `expires_in_days = 90`.
- **`shoehorn_k8s_agent`**: `terraform destroy` no longer fails when the agent is already gone. Shoehorn 0.7.0 made the agent delete tenant-scoped, so it answers 404 where it previously deleted unconditionally. Destroying twice, or destroying after the cluster was removed elsewhere, errored out and left the resource stuck in state. A 404 is now treated as success, matching every other resource in the provider. Any other failure still surfaces as an error.

### Deprecated

- **`shoehorn_tenant_settings`**: `platform_description` and `company_name` no longer do anything. Shoehorn stopped using them, and the provider no longer sends them. Remove them from your configuration and use `platform_name` for the name shown in the header.

### Security

- Fixed known vulnerabilities in Go and in the gRPC and networking libraries the provider uses.

## [0.2.3] - 2026-06-30

### Added

- **`shoehorn_notification_subscription`**: manages a notification subscription that sends platform events to a channel for a team or a user.
  - Arguments: `scope`, `scope_id`, `name`, `enabled`, `event_types`, `min_severity`, `entity_filter`, `channel_type`, `cadence`, `cadence_config`
  - Channel settings go in a `slack`, `webhook` or `email` block. `inapp` needs no block.
  - Channel secrets take a `secret://NAME` or `env://VAR` reference only. A plain secret is refused at plan, so it never lands in Terraform state.
  - Changing `scope`, `scope_id` or `channel_type` replaces the subscription.
  - Import with `terraform import` and an ID of the form `scope/scope_id/id`.
- **`shoehorn_governance_actions`**: filter by `assigned_to` (a user or a team) and by `closed` (resolved, dismissed or won't fix).

## [0.2.2] - 2026-05-07

### Added

- **`shoehorn_forge_mold`**: manage Forge molds.
- **`shoehorn_forge_approval_policy`**: manage Forge approval policies and their approval steps.
- **`shoehorn_marketplace_installation`**: install marketplace items and manage their configuration.
- **`shoehorn_governance_action`**: manage governance actions.
- **Data sources**: `shoehorn_forge_molds`, `shoehorn_marketplace_items`, `shoehorn_gitops_resources` and `shoehorn_governance_actions`.
- **`shoehorn_tenant_settings`**: `hidden_pages` hides pages from users who aren't admins, and the `forge` block sets which GitHub organizations Forge templates can use (`allowed_orgs`) and the default one (`default_org`).
- **Docs**: how to configure the provider in a module that manages no Shoehorn resources.

### Fixed

- **`shoehorn_team`**: an empty `display_name` or `description` no longer shows a diff on every plan.
- **`shoehorn_k8s_agent`**: an agent registered without an expiry date no longer fails the apply with an inconsistent result.

## [0.2.1] - 2026-03-27

### Fixed

- **`shoehorn_team`**: creating a team whose slug is already taken now says so, and tells you how to import it, instead of failing with a generic error.
- **`shoehorn_team`**: members set when a team is created were lost, and the apply failed with "inconsistent result after apply". They're now kept.

## [0.2.0] - 2026-03-22

### Added

- **`shoehorn_group_role_mapping`** resource: Maps IdP groups to Cerbos roles so all members of a group inherit that role
  - Attributes: `group_name`, `role_name`, `auth_provider`, `description`
  - Composite ID format: `group_name:role_name`
  - Import support via `terraform import`
  - All fields force replacement (immutable resource)
- **`shoehorn_users`** data source: Lists all users from the IdP directory
  - Returns: `id`, `username`, `first_name`, `last_name`, `email`, `enabled`, `git_provider`
  - Nested `bundles` with role bundle assignments per user
- **`shoehorn_groups`** data source: Lists all IdP groups with their role mappings
  - Returns: `id`, `name`, `path`, `member_count`
  - Nested `roles` with `role_name`, `bundle_display_name`, `provider`
- **Client APIs**: `ListGroups`, `GetGroupRoles`, `AssignGroupRole`, `RemoveGroupRole`, `ListDirectoryUsers`, `GetDirectoryUser`
- **Error helpers**: `IsNotFound` utility and `ErrNotFound` sentinel error (refactored from client)
- **CI pipeline**: GitHub Actions workflow for build, vet, and test on push/PR
- **Dependabot**: Automated dependency updates for Go modules and GitHub Actions

### Fixed

- **`shoehorn_group_role_mapping`**: Renamed `provider` attribute to `auth_provider` — `provider` is a reserved Terraform root attribute name which prevented the provider schema from loading
- **`shoehorn_team`**: Fixed members state drift in Create and Update — when the API response omits members, the provider now preserves the planned value instead of setting it to null, preventing "inconsistent result after apply" errors

### Changed

- **Dependencies**: Upgraded core Terraform SDK packages
  - `terraform-plugin-framework` v1.17.0 → v1.19.0
  - `terraform-plugin-go` v0.29.0 → v0.31.0
  - `google.golang.org/grpc` v1.75.1 → v1.79.2
  - `google.golang.org/protobuf` v1.36.9 → v1.36.11
- **Client**: Added trace logging for all API requests/responses, warn logging for retries, error logging for final failures

## [0.1.1] - 2026-02-15

### Added

- **`shoehorn_tenant_settings`**: Announcement bar configuration support
  - New nested `announcement` block with fields: `enabled`, `message`, `type`, `pinned`, `link_url`, `link_text`, `updated_at`
  - Announcement types: `info`, `warning`, `error`, `success`
  - Optional dismissible or pinned announcements
- **Validators**: Input validation for tenant settings
  - Hex color validation for `primary_color`, `secondary_color`, `accent_color` (format: `#RRGGBB`)
  - Enum validation for `default_theme` (values: `light`, `dark`, `system`)
  - Enum validation for `announcement.type` (values: `info`, `warning`, `error`, `success`)

### Changed

- **`shoehorn_tenant_settings`**: Enhanced documentation with complete examples
  - Full configuration example with all appearance and announcement fields
  - Minimal configuration example
  - Example without announcement
- **Tests**: Increased test coverage from 194 to 229 tests
  - Added 5 announcement-specific tests
  - Added 8 client tests for new functionality
  - Added 27 resource tests for validation and announcement handling

## [0.1.0] - 2026-02-06

### Added

- **Provider**: Initial release with API key authentication and environment variable support (`SHOEHORN_HOST`, `SHOEHORN_API_KEY`)
- **Resources**:
  - `shoehorn_entity` - Manage catalog entities with links, relations, licenses, interfaces, tags, and changelog path
  - `shoehorn_team` - Manage teams with member assignments and roles
  - `shoehorn_tenant_settings` - Configure portal branding and appearance
  - `shoehorn_platform_policy` - Configure governance policies (pre-seeded, config-only)
  - `shoehorn_feature_flag` - Manage feature flags
  - `shoehorn_api_key` - Provision API keys with scoped permissions
  - `shoehorn_user_role` - Assign RBAC roles to users
  - `shoehorn_integration` - Configure third-party integrations
  - `shoehorn_k8s_agent` - Register Kubernetes cluster agents
- **Data Sources**:
  - `shoehorn_entities` - List all catalog entities
  - `shoehorn_teams` - List all teams
  - `shoehorn_feature_flags` - List all feature flags
  - `shoehorn_integrations` - List all integrations
  - `shoehorn_api_keys` - List all API keys
  - `shoehorn_k8s_agents` - List all K8s agents
  - `shoehorn_platform_policies` - List all platform policies
- **Import support** for all resources
- **Retry logic** with 3 attempts for EOF, connection reset, and 5xx errors
- 197+ unit tests with full CRUD lifecycle coverage

[Unreleased]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.2.3...v0.3.0
[0.2.3]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/shoehorn-dev/terraform-provider-shoehorn/releases/tag/v0.1.0
