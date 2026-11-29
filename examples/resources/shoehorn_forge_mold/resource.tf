# A mold that creates an empty GitHub repository.
resource "shoehorn_forge_mold" "github_repo" {
  slug        = "create-github-repo"
  name        = "Create GitHub repository"
  description = "An empty repository with branch protection"
  version     = "1.0.0"
  visibility  = "tenant"
  category    = "repository"
  tags        = ["github", "repository"]

  # The form people fill in when they use the mold, as JSON Schema.
  schema_json = jsonencode({
    type = "object"
    properties = {
      name = { type = "string", title = "Repository name" }
    }
    required = ["name"]
  })

  actions = [
    {
      action  = "github.repo.create"
      label   = "Create repository"
      primary = true
    }
  ]
}
