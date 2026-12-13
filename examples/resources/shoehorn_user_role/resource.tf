# Assign a role to a user
resource "shoehorn_user_role" "admin_user" {
  user_id = "3f2b6c1e-8a4d-4f7b-9c2e-5d1a7b9e0c34"
  role    = "tenant:admin"
}
