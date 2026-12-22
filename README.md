# Burst provider for OpenTofu and Terraform

Keeps a [Burst](https://github.com/barbacane-dev/burst) workspace in code: channels, memberships, the identity provider groups that grant membership, webhooks, bots and their API keys, and custom emoji. Every resource reads back what it manages, so a change made in Burst's UI shows in the next plan, and imports by ID, so an existing workspace can be adopted with `import` blocks.

The provider manages configuration only; it never reads or writes messages.

## Usage

```hcl
terraform {
  required_providers {
    burst = {
      source = "barbacane-dev/burst"
    }
  }
}

provider "burst" {
  url = "https://chat.example.com"
  # api_key from BURST_API_KEY: the key of a bot with the admin role.
}

resource "burst_channel" "incidents" {
  name = "Incidents"
  kind = "private"
}

# Everyone in the identity provider's "sre" group joins the channel.
resource "burst_channel_group_binding" "sre" {
  channel_id = burst_channel.incidents.id
  group      = "sre"
}

resource "burst_webhook" "pager" {
  channel_id = burst_channel.incidents.id
  kind       = "outgoing"
  name       = "Pager"
  url        = "https://pager.example.com/hooks/burst"
}
```

| Resource | Manages |
|----------|---------|
| `burst_channel` | A public or private channel. Destroying it archives it, unless `delete_on_destroy` is set. |
| `burst_channel_member` | A user's membership of a channel and their role in it. |
| `burst_channel_group_binding` | Membership of a channel for everyone in an identity provider group. |
| `burst_webhook` | An incoming or outgoing webhook. |
| `burst_bot` | A bot account. |
| `burst_api_key` | An API key of a bot. |
| `burst_user_role` | The instance role of a user or bot. |
| `burst_custom_emoji` | A custom emoji, from an image file. |

Data sources `burst_channel` and `burst_user` look objects up by ID, slug, name, username or email.

The documentation of every resource is in [`docs/`](docs/index.md).

## Compatibility

Each release is generated from the API specification of a Burst release, named in [`api/BURST_REF`](api/BURST_REF). The provider warns when the Burst it talks to serves another API version. The admin API it needs ships in Burst 0.3.0.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Apache License 2.0](LICENSE)
