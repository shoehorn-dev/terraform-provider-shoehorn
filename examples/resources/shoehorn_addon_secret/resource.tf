# Install the addon, then set the secret its config needs. Referencing the
# installation's slug makes Terraform install the addon first, and remove the
# secret before uninstalling it.
resource "shoehorn_marketplace_installation" "jira" {
  slug = "jira-sync"

  config_json = jsonencode({
    jira_base_url = "https://example.atlassian.net"
    jira_email    = "platform@example.com"
  })
}

# Terraform 1.11 or later: value_wo never lands in plan or state.
# Raise value_wo_version whenever the token changes.
resource "shoehorn_addon_secret" "jira_api_token" {
  addon_slug       = shoehorn_marketplace_installation.jira.slug
  key              = "jira_api_token"
  value_wo         = var.jira_api_token
  value_wo_version = 1
}

variable "jira_api_token" {
  type      = string
  sensitive = true
  ephemeral = true
}
