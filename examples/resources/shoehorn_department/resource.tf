# A top-level department with two managers
resource "shoehorn_department" "engineering" {
  name             = "Engineering"
  description      = "Builds and runs the product"
  manager_user_ids = ["alice@example.com", "bob@example.com"]
}

# A department inside Engineering
resource "shoehorn_department" "platform" {
  name                 = "Platform"
  parent_department_id = shoehorn_department.engineering.id
}
