data "burst_user" "alice" {
  username = "alice"
}

resource "burst_channel_member" "alice" {
  channel_id = burst_channel.incidents.id
  user_id    = data.burst_user.alice.id
  role       = "moderator"
}
