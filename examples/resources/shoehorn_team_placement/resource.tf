# Checkout sits in the Engineering department
resource "shoehorn_team_placement" "checkout" {
  team_id       = shoehorn_team.checkout.id
  department_id = shoehorn_department.engineering.id
}

# Payments sits under the Checkout team, and so in Engineering too
resource "shoehorn_team_placement" "payments" {
  team_id        = shoehorn_team.payments.id
  parent_team_id = shoehorn_team.checkout.id
}
