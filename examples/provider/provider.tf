terraform {
  required_providers {
    burst = {
      source = "barbacane-dev/burst"
    }
  }
}

# The URL and credential can also come from BURST_URL and BURST_API_KEY.
provider "burst" {
  url     = "https://chat.example.com"
  api_key = var.burst_api_key
}

variable "burst_api_key" {
  type      = string
  sensitive = true
}
