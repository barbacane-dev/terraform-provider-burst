package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
)

// The acceptance tests run against the Burst that BURST_URL names, with an
// admin credential in BURST_TOKEN or BURST_API_KEY: see testenv/up.sh.

func factories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"burst": providerserver.NewProtocol6WithError(New("test")()),
	}
}

func preCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("BURST_URL") == "" || os.Getenv("BURST_TOKEN") == "" && os.Getenv("BURST_API_KEY") == "" {
		t.Fatal("set BURST_URL and BURST_TOKEN or BURST_API_KEY: source testenv/.env after testenv/up.sh")
	}
}

func apiClient(t *testing.T) *client.Client {
	t.Helper()
	cred := os.Getenv("BURST_TOKEN")
	if cred == "" {
		cred = os.Getenv("BURST_API_KEY")
	}
	c, err := client.New(client.Config{URL: os.Getenv("BURST_URL"), Credential: cred})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func suffix() string { return acctest.RandStringFromCharSet(8, "abcdefghijklmnopqrstuvwxyz0123456789") }

// captureID reads a resource's id from state into dst.
func captureID(name string, dst *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		*dst = rs.Primary.ID
		return nil
	}
}

// captureAttr reads a resource attribute from state into dst.
func captureAttr(name, key string, dst *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		*dst = rs.Primary.Attributes[key]
		return nil
	}
}

func importID(name string, keys ...string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return "", fmt.Errorf("%s not in state", name)
		}
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = rs.Primary.Attributes[k]
		}
		return strings.Join(parts, "/"), nil
	}
}

func get(t *testing.T, path string) (map[string]any, error) {
	return apiClient(t).Do(context.Background(), http.MethodGet, path, nil)
}

func TestAccChannel(t *testing.T) {
	s := suffix()
	var id string
	config := func(topic string) string {
		return fmt.Sprintf(`
resource "burst_channel" "c" {
  name  = "TF %[1]s"
  slug  = "tf-%[1]s"
  topic = %[2]q
}`, s, topic)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		CheckDestroy: func(*terraform.State) error {
			obj, err := get(t, "/api/admin/channels/"+id)
			if err != nil {
				return err
			}
			if obj["isArchived"] != true {
				return fmt.Errorf("destroy should archive %s: %v", id, obj)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config("first"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("burst_channel.c", "id", regexp.MustCompile(`^ch_`)),
					resource.TestCheckResourceAttr("burst_channel.c", "kind", "public"),
					resource.TestCheckResourceAttr("burst_channel.c", "is_archived", "false"),
					resource.TestCheckResourceAttr("burst_channel.c", "delete_on_destroy", "false"),
					resource.TestCheckResourceAttr("burst_channel.c", "topic", "first"),
					captureID("burst_channel.c", &id),
				),
			},
			{
				Config: config("second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_channel.c", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("burst_channel.c", "topic", "second"),
			},
			{
				// A rename outside OpenTofu shows as drift.
				PreConfig: func() {
					if _, err := apiClient(t).Do(context.Background(), http.MethodPatch, "/api/admin/channels/"+id, map[string]any{"name": "renamed"}); err != nil {
						t.Fatal(err)
					}
				},
				Config:             config("second"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config("second"),
				Check:  resource.TestCheckResourceAttr("burst_channel.c", "name", "TF "+s),
			},
			{
				ResourceName:      "burst_channel.c",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccChannelDeleteOnDestroy(t *testing.T) {
	s := suffix()
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, err := get(t, "/api/admin/channels/"+id); !client.IsNotFound(err) {
				return fmt.Errorf("%s should be deleted, got %w", id, err)
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "burst_channel" "c" {
  name              = "TF %[1]s"
  kind              = "private"
  delete_on_destroy = true
}`, s),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("burst_channel.c", "kind", "private"),
				resource.TestCheckResourceAttrSet("burst_channel.c", "slug"),
				captureID("burst_channel.c", &id),
			),
		}},
	})
}

func TestAccMembershipAndGroupBinding(t *testing.T) {
	s := suffix()
	config := func(memberRole, bindingRole string) string {
		return fmt.Sprintf(`
resource "burst_channel" "c" {
  name              = "TF %[1]s"
  delete_on_destroy = true
}

resource "burst_bot" "b" {
  username     = "tf-%[1]s"
  display_name = "TF %[1]s"
}

resource "burst_channel_member" "m" {
  channel_id = burst_channel.c.id
  user_id    = burst_bot.b.id
  role       = %[2]q
}

resource "burst_channel_group_binding" "g" {
  channel_id = burst_channel.c.id
  group      = "tf-%[1]s"
  role       = %[3]q
}`, s, memberRole, bindingRole)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: config("moderator", "member"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_channel_member.m", "role", "moderator"),
					resource.TestCheckResourceAttrSet("burst_channel_member.m", "joined_at"),
					resource.TestCheckNoResourceAttr("burst_channel_member.m", "binding_id"),
					resource.TestMatchResourceAttr("burst_channel_group_binding.g", "id", regexp.MustCompile(`^gb_`)),
					resource.TestCheckResourceAttrPair("burst_channel_group_binding.g", "channel_id", "burst_channel.c", "id"),
					func(st *terraform.State) error {
						m := st.RootModule().Resources["burst_channel_member.m"].Primary.Attributes
						c := st.RootModule().Resources["burst_channel.c"].Primary.Attributes
						b := st.RootModule().Resources["burst_bot.b"].Primary.Attributes
						if want := c["id"] + "/" + b["id"]; m["id"] != want {
							return fmt.Errorf("member id = %q, want %q", m["id"], want)
						}
						return nil
					},
				),
			},
			{
				Config: config("member", "moderator"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_channel_member.m", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("burst_channel_group_binding.g", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_channel_member.m", "role", "member"),
					resource.TestCheckResourceAttr("burst_channel_group_binding.g", "role", "moderator"),
				),
			},
			{
				ResourceName:      "burst_channel_member.m",
				ImportState:       true,
				ImportStateIdFunc: importID("burst_channel_member.m", "channel_id", "user_id"),
				ImportStateVerify: true,
			},
			{
				ResourceName:      "burst_channel_group_binding.g",
				ImportState:       true,
				ImportStateIdFunc: importID("burst_channel_group_binding.g", "channel_id", "id"),
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccWebhooks(t *testing.T) {
	s := suffix()
	config := func(outName string, active bool) string {
		return fmt.Sprintf(`
resource "burst_channel" "c" {
  name              = "TF %[1]s"
  delete_on_destroy = true
}

resource "burst_webhook" "in" {
  channel_id = burst_channel.c.id
  kind       = "incoming"
  name       = "in"
}

resource "burst_webhook" "out" {
  channel_id = burst_channel.c.id
  kind       = "outgoing"
  name       = %[2]q
  url        = "https://example.com/hook"
  is_active  = %[3]t
}`, s, outName, active)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: config("out", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("burst_webhook.in", "id", regexp.MustCompile(`^wh_`)),
					resource.TestCheckResourceAttrSet("burst_webhook.in", "token"),
					resource.TestCheckResourceAttr("burst_webhook.in", "is_active", "true"),
					// Only the update request takes is_active: the provider
					// applies it right after creating the webhook.
					resource.TestCheckResourceAttr("burst_webhook.out", "is_active", "false"),
					resource.TestCheckResourceAttr("burst_webhook.out", "url", "https://example.com/hook"),
				),
			},
			{
				Config: config("out2", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_webhook.out", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_webhook.out", "name", "out2"),
					resource.TestCheckResourceAttr("burst_webhook.out", "is_active", "true"),
					resource.TestCheckResourceAttrSet("burst_webhook.in", "token"),
				),
			},
			{
				ResourceName:            "burst_webhook.in",
				ImportState:             true,
				ImportStateIdFunc:       importID("burst_webhook.in", "channel_id", "id"),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token"},
			},
		},
	})
}

// TestAccBotKeyAndRole gives a bot the admin role and an API key.
func TestAccBotKeyAndRole(t *testing.T) {
	s := suffix()
	config := func(displayName string) string {
		return fmt.Sprintf(`
resource "burst_bot" "b" {
  username     = "tf-%[1]s"
  display_name = %[2]q
}

resource "burst_user_role" "r" {
  user_id = burst_bot.b.id
  role    = "admin"
}

resource "burst_api_key" "k" {
  bot_id     = burst_bot.b.id
  name       = "acceptance"
  depends_on = [burst_user_role.r]
}
`, s, displayName)
	}
	var botID, secret string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		CheckDestroy: func(*terraform.State) error {
			obj, err := get(t, "/api/admin/bots/"+botID)
			if err != nil {
				return err
			}
			if obj["deactivatedAt"] == nil || obj["role"] != "member" {
				return fmt.Errorf("destroy should deactivate the bot and reset its role: %v", obj)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config("TF " + s),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_user_role.r", "role", "admin"),
					resource.TestMatchResourceAttr("burst_api_key.k", "secret", regexp.MustCompile(`^burst_[0-9a-f]{64}$`)),
					resource.TestMatchResourceAttr("burst_api_key.k", "prefix", regexp.MustCompile(`^burst_[0-9a-f]{8}$`)),
					resource.TestCheckResourceAttr("burst_bot.b", "is_bot", "true"),
					captureID("burst_bot.b", &botID),
					captureAttr("burst_api_key.k", "secret", &secret),
					func(*terraform.State) error {
						// The key authenticates as its bot.
						c, err := client.New(client.Config{URL: os.Getenv("BURST_URL"), Credential: secret})
						if err != nil {
							return err
						}
						me, err := c.Do(context.Background(), http.MethodGet, "/api/users/me", nil)
						if err != nil {
							return err
						}
						if me["id"] != botID {
							return fmt.Errorf("the key authenticates as %v, want %s", me["id"], botID)
						}
						return nil
					},
				),
			},
			{
				// A refresh keeps the secret, which Burst returns only once.
				Config: config("TF renamed " + s),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_bot.b", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("burst_api_key.k", plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_bot.b", "display_name", "TF renamed "+s),
					func(st *terraform.State) error {
						if got := st.RootModule().Resources["burst_api_key.k"].Primary.Attributes["secret"]; got != secret {
							return fmt.Errorf("secret changed in state")
						}
						return nil
					},
				),
			},
			{
				ResourceName:            "burst_api_key.k",
				ImportState:             true,
				ImportStateIdFunc:       importID("burst_api_key.k", "bot_id", "id"),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"secret", "last_used_at"},
			},
			{
				ResourceName:      "burst_user_role.r",
				ImportState:       true,
				ImportStateIdFunc: importID("burst_user_role.r", "user_id"),
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccProviderWithAPIKey runs the provider on a bot's API key from
// BURST_API_KEY, as a pipeline would.
func TestAccProviderWithAPIKey(t *testing.T) {
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("acceptance test: set %s", resource.EnvTfAcc)
	}
	preCheck(t)
	s := suffix()
	admin := apiClient(t)
	ctx := context.Background()
	bot, err := admin.Do(ctx, http.MethodPost, "/api/admin/bots", map[string]any{"username": "tf-key-" + s, "displayName": "TF key " + s})
	if err != nil {
		t.Fatal(err)
	}
	botID, _ := bot["id"].(string)
	t.Cleanup(func() { _, _ = admin.Do(ctx, http.MethodDelete, "/api/admin/bots/"+botID, nil) })
	if _, err := admin.Do(ctx, http.MethodPatch, "/api/admin/users/"+botID, map[string]any{"role": "admin"}); err != nil {
		t.Fatal(err)
	}
	key, err := admin.Do(ctx, http.MethodPost, "/api/admin/bots/"+botID+"/keys", map[string]any{"name": "acceptance"})
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := key["secret"].(string)
	t.Setenv("BURST_TOKEN", "")
	t.Setenv("BURST_API_KEY", secret)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "burst_channel" "c" {
  name              = "TF key %[1]s"
  delete_on_destroy = true
}`, s),
			// Burst records the key's bot as the channel's creator.
			Check: resource.TestCheckResourceAttr("burst_channel.c", "created_by", botID),
		}},
	})
}

func TestAccCustomEmoji(t *testing.T) {
	s := strings.ReplaceAll(suffix(), "-", "")
	dir := t.TempDir()
	image := filepath.Join(dir, "emoji.png")
	copyFile(t, "testdata/emoji-red.png", image)
	config := fmt.Sprintf(`
resource "burst_custom_emoji" "e" {
  shortcode  = "tf_%[1]s"
  image_file = %[2]q
}`, s, image)
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		CheckDestroy: func(*terraform.State) error {
			if _, err := get(t, "/api/admin/emojis/"+id); !client.IsNotFound(err) {
				return fmt.Errorf("%s should be deleted, got %w", id, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_custom_emoji.e", "image_sha256", fileSHA256(t, "testdata/emoji-red.png")),
					resource.TestCheckResourceAttrSet("burst_custom_emoji.e", "image_url"),
				),
			},
			{
				// New content at the same path replaces the emoji.
				PreConfig: func() { copyFile(t, "testdata/emoji-blue.png", image) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_custom_emoji.e", plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("burst_custom_emoji.e", "image_sha256", fileSHA256(t, "testdata/emoji-blue.png")),
					captureID("burst_custom_emoji.e", &id),
				),
			},
			{
				ResourceName:            "burst_custom_emoji.e",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"image_file", "image_sha256"},
			},
		},
	})
}

func TestAccDataSources(t *testing.T) {
	s := suffix()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "burst_channel" "c" {
  name              = "TF %[1]s"
  slug              = "tf-%[1]s"
  delete_on_destroy = true
}

resource "burst_bot" "b" {
  username     = "tf-%[1]s"
  display_name = "TF %[1]s"
}

data "burst_channel" "by_slug" {
  slug = burst_channel.c.slug
}

data "burst_channel" "by_id" {
  id = burst_channel.c.id
}

data "burst_user" "bot" {
  username = burst_bot.b.username
}

data "burst_user" "by_id" {
  id = burst_bot.b.id
}
`, s),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("data.burst_channel.by_slug", "id", "burst_channel.c", "id"),
				resource.TestCheckResourceAttr("data.burst_channel.by_id", "name", "TF "+s),
				resource.TestCheckResourceAttrPair("data.burst_user.bot", "id", "burst_bot.b", "id"),
				resource.TestCheckResourceAttr("data.burst_user.bot", "is_bot", "true"),
				resource.TestCheckResourceAttr("data.burst_user.by_id", "username", "tf-"+s),
			),
		}},
	})
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fileSHA256(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
