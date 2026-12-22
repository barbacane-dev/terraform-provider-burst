resource "burst_user_role" "deploy" {
  user_id = burst_bot.deploy.id
  role    = "integrator"
}
