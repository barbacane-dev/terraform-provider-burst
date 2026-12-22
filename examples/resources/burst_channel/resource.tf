resource "burst_channel" "engineering" {
  name        = "Engineering"
  slug        = "engineering"
  topic       = "Builds, reviews and releases"
  description = "Where the engineering team works."
}

resource "burst_channel" "incidents" {
  name = "Incidents"
  kind = "private"
}
