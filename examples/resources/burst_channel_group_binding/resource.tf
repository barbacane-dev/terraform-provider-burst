# Everyone in the identity provider's "sre" group joins the channel.
resource "burst_channel_group_binding" "sre" {
  channel_id = burst_channel.incidents.id
  group      = "sre"
  role       = "member"
}
