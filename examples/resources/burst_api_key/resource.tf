resource "burst_user_role" "deploy" {
  user_id = burst_bot.deploy.id
  role    = "integrator"
}

resource "burst_api_key" "deploy" {
  bot_id     = burst_bot.deploy.id
  name       = "deploy-pipeline"
  expires_at = "2027-12-31T23:59:59Z"
}

output "deploy_api_key" {
  value     = burst_api_key.deploy.secret
  sensitive = true
}
