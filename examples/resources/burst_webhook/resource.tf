resource "burst_webhook" "ci" {
  channel_id = burst_channel.engineering.id
  kind       = "incoming"
  name       = "CI"
}

resource "burst_webhook" "pager" {
  channel_id = burst_channel.incidents.id
  kind       = "outgoing"
  name       = "Pager"
  url        = "https://pager.example.com/hooks/burst"
}

# The token of an incoming webhook, for the system that posts to it.
output "ci_webhook_token" {
  value     = burst_webhook.ci.token
  sensitive = true
}
