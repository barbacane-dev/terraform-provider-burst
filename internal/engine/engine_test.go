package engine

import (
	"context"
	"fmt"
	"net/http/httptest"
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

// widget exercises every attribute kind of a top-level resource.
var widget = &descriptor.Resource{
	Name:        "widget",
	Description: "A widget.",
	IDParam:     "widgetId",
	IDField:     "id",
	Create:      &descriptor.Operation{Method: "POST", Path: "/api/widgets", ContentType: "application/json"},
	Read:        &descriptor.Operation{Method: "GET", Path: "/api/widgets/{widgetId}"},
	Update:      &descriptor.Operation{Method: "PATCH", Path: "/api/widgets/{widgetId}", ContentType: "application/json"},
	Delete:      &descriptor.Operation{Method: "DELETE", Path: "/api/widgets/{widgetId}"},
	List:        &descriptor.Operation{Method: "GET", Path: "/api/widgets", Paged: true},
	Attributes: []descriptor.Attribute{
		{Name: "name", JSON: "name", Type: descriptor.String, Mode: descriptor.Required, InCreate: true, InUpdate: true},
		{Name: "kind", JSON: "kind", Type: descriptor.String, Mode: descriptor.Optional, Default: "small", InCreate: true, ForceNew: true, Enum: []string{"small", "large"}},
		{Name: "note", JSON: "note", Type: descriptor.String, Mode: descriptor.Optional, InCreate: true, InUpdate: true},
		{Name: "enabled", JSON: "enabled", Type: descriptor.Bool, Mode: descriptor.Optional, InUpdate: true},
		{Name: "expires_at", JSON: "expiresAt", Type: descriptor.DateTime, Mode: descriptor.Optional, InCreate: true, ForceNew: true},
		{Name: "size", JSON: "size", Type: descriptor.Int, Mode: descriptor.Computed},
		{Name: "updated_at", JSON: "updatedAt", Type: descriptor.DateTime, Mode: descriptor.Computed, Volatile: true},
		{Name: "token", JSON: "token", Type: descriptor.String, Mode: descriptor.Computed, CreateOnly: true, Sensitive: true},
	},
	DataSource:            true,
	DataSourceDescription: "Looks up a widget.",
	Lookup:                []string{"name"},
}

// part is identified by its parent and a user, like a channel membership.
var part = &descriptor.Resource{
	Name:        "part",
	Description: "A part of a box.",
	Parents:     []descriptor.Parent{{Param: "boxId", Attribute: "box_id"}},
	IDParam:     "userId",
	IDField:     "userId",
	Create:      &descriptor.Operation{Method: "POST", Path: "/api/boxes/{boxId}/parts", ContentType: "application/json"},
	Read:        &descriptor.Operation{Method: "GET", Path: "/api/boxes/{boxId}/parts/{userId}"},
	Update:      &descriptor.Operation{Method: "PATCH", Path: "/api/boxes/{boxId}/parts/{userId}", ContentType: "application/json"},
	Delete:      &descriptor.Operation{Method: "DELETE", Path: "/api/boxes/{boxId}/parts/{userId}"},
	Attributes: []descriptor.Attribute{
		{Name: "box_id", Type: descriptor.String, Mode: descriptor.Required, ForceNew: true},
		{Name: "user_id", JSON: "userId", Type: descriptor.String, Mode: descriptor.Required, InCreate: true, ForceNew: true},
		{Name: "role", JSON: "role", Type: descriptor.String, Mode: descriptor.Optional, Default: "member", InCreate: true, InUpdate: true, UpdateRequired: true},
		{Name: "label", JSON: "label", Type: descriptor.String, Mode: descriptor.Optional, InUpdate: true},
	},
}

type testProvider struct{ url string }

func (p *testProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "burst"
}

func (p *testProvider) Schema(context.Context, provider.SchemaRequest, *provider.SchemaResponse) {}

func (p *testProvider) Configure(_ context.Context, _ provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	c, err := client.New(client.Config{URL: p.url})
	if err != nil {
		resp.Diagnostics.AddError("client", err.Error())
		return
	}
	resp.ResourceData, resp.DataSourceData = c, c
}

func (p *testProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{NewResource(widget, nil), NewResource(part, nil)}
}

func (p *testProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{NewDataSource(widget)}
}

func setup(t *testing.T) (*fakeAPI, map[string]func() (tfprotov6.ProviderServer, error)) {
	t.Helper()
	api := newFakeAPI()
	api.keyFields["parts"] = "userId"
	api.onCreate["widgets"] = func(o map[string]any) {
		o["size"] = 1
		if _, ok := o["kind"]; !ok {
			o["kind"] = "small"
		}
		o["enabled"] = true
	}
	api.createOnly["widgets"] = func(o map[string]any) map[string]any {
		return map[string]any{"token": "secret-" + o["id"].(string)}
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return api, map[string]func() (tfprotov6.ProviderServer, error){
		"burst": providerserver.NewProtocol6WithError(&testProvider{url: srv.URL}),
	}
}

func TestWidgetLifecycle(t *testing.T) {
	api, factories := setup(t)
	var mark int
	var firstID string

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{
				Config: `resource "burst_widget" "w" {
  name = "a"
  note = "n"
}`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("burst_widget.w", "id", "widget_1"),
					tfresource.TestCheckResourceAttr("burst_widget.w", "kind", "small"),
					tfresource.TestCheckResourceAttr("burst_widget.w", "enabled", "true"),
					tfresource.TestCheckResourceAttr("burst_widget.w", "size", "1"),
					tfresource.TestCheckResourceAttr("burst_widget.w", "token", "secret-widget_1"),
					captureID("burst_widget.w", &firstID),
					func(*terraform.State) error { mark = api.count(); return nil },
				),
			},
			{
				// An in-place update sends only what changed.
				Config: `resource "burst_widget" "w" {
  name = "b"
  note = "n"
}`,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_widget.w", plancheck.ResourceActionUpdate),
				}},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("burst_widget.w", "id", "widget_1"),
					tfresource.TestCheckResourceAttr("burst_widget.w", "token", "secret-widget_1"),
					func(*terraform.State) error {
						return expectWrites(api.writes(mark), request{Method: "PATCH", Path: "/api/widgets/widget_1", Body: map[string]any{"name": "b"}})
					},
				),
			},
			{
				// A change made outside OpenTofu shows in the next plan.
				PreConfig: func() { api.set("/api/widgets/widget_1", "name", "drifted") },
				Config: `resource "burst_widget" "w" {
  name = "b"
  note = "n"
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				// An attribute set only at creation replaces the object.
				Config: `resource "burst_widget" "w" {
  name = "b"
  note = "n"
  kind = "large"
}`,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_widget.w", plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: tfresource.TestCheckResourceAttr("burst_widget.w", "id", "widget_2"),
			},
			{
				// An object deleted outside OpenTofu is created again.
				PreConfig: func() { api.remove("/api/widgets/widget_2") },
				Config: `resource "burst_widget" "w" {
  name = "b"
  note = "n"
  kind = "large"
}`,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("burst_widget.w", plancheck.ResourceActionCreate),
				}},
				Check: tfresource.TestCheckResourceAttr("burst_widget.w", "id", "widget_3"),
			},
			{
				// Import reads every attribute but the create-only token.
				ResourceName:            "burst_widget.w",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token"},
			},
		},
	})
	if firstID != "widget_1" {
		t.Fatalf("first id = %q", firstID)
	}
}

func TestUpdateOnlyAttributeAtCreation(t *testing.T) {
	api, factories := setup(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{{
			Config: `resource "burst_widget" "w" {
  name    = "a"
  enabled = false
}`,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("burst_widget.w", "enabled", "false"),
				func(*terraform.State) error {
					return expectWrites(api.writes(0),
						request{Method: "POST", Path: "/api/widgets", Body: map[string]any{"name": "a", "kind": "small"}},
						request{Method: "PATCH", Path: "/api/widgets/widget_1", Body: map[string]any{"enabled": false}},
					)
				},
			),
		}},
	})
}

func TestTimesCompareAsInstants(t *testing.T) {
	_, factories := setup(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{
				// Burst returns 2030-01-01T00:00:00Z; the configured offset
				// form is the same instant, so neither apply nor plan fails.
				Config: `resource "burst_widget" "w" {
  name       = "a"
  expires_at = "2030-01-01T01:00:00+01:00"
}`,
			},
			{
				Config: `resource "burst_widget" "w" {
  name       = "a"
  expires_at = "2030-01-01T01:00:00+01:00"
}`,
				PlanOnly: true,
			},
		},
	})
}

func TestCompositeID(t *testing.T) {
	api, factories := setup(t)
	var mark int
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{
				Config: `resource "burst_part" "p" {
  box_id  = "box_1"
  user_id = "usr_1"
}`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("burst_part.p", "id", "box_1/usr_1"),
					tfresource.TestCheckResourceAttr("burst_part.p", "role", "member"),
					func(*terraform.State) error { mark = api.count(); return nil },
				),
			},
			{
				// The update request requires role, so it is sent with the
				// attribute that changed.
				Config: `resource "burst_part" "p" {
  box_id  = "box_1"
  user_id = "usr_1"
  label   = "x"
}`,
				Check: func(*terraform.State) error {
					return expectWrites(api.writes(mark), request{Method: "PATCH", Path: "/api/boxes/box_1/parts/usr_1", Body: map[string]any{"label": "x", "role": "member"}})
				},
			},
			{
				ResourceName:      "burst_part.p",
				ImportState:       true,
				ImportStateId:     "box_1/usr_1",
				ImportStateVerify: true,
			},
			{
				ResourceName:  "burst_part.p",
				ImportState:   true,
				ImportStateId: "usr_1",
				ExpectError:   regexp.MustCompile(`expected <box_id>/<user_id>`),
			},
		},
	})
}

// TestDataSourceLookupPages finds the last of three widgets one per page.
func TestDataSourceLookupPages(t *testing.T) {
	api, factories := setup(t)
	api.pageSize = 1
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{
				Config:      `data "burst_widget" "x" { name = "missing" }`,
				ExpectError: regexp.MustCompile(`no widget has name "missing"`),
			},
			{
				Config:      `data "burst_widget" "x" {}`,
				ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured`),
			},
			{
				Config: `
resource "burst_widget" "a" { name = "a" }
resource "burst_widget" "b" {
  name       = "b"
  depends_on = [burst_widget.a]
}
resource "burst_widget" "c" {
  name       = "c"
  depends_on = [burst_widget.b]
}
`,
			},
			{
				Config: `
resource "burst_widget" "a" { name = "a" }
resource "burst_widget" "b" {
  name       = "b"
  depends_on = [burst_widget.a]
}
resource "burst_widget" "c" {
  name       = "c"
  depends_on = [burst_widget.b]
}

data "burst_widget" "by_name" { name = "c" }
data "burst_widget" "by_id" { id = burst_widget.b.id }
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair("data.burst_widget.by_name", "id", "burst_widget.c", "id"),
					tfresource.TestCheckResourceAttr("data.burst_widget.by_id", "name", "b"),
					tfresource.TestCheckNoResourceAttr("data.burst_widget.by_id", "token"),
				),
			},
		},
	})
}

func captureID(name string, dst *string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		*dst = rs.Primary.ID
		return nil
	}
}

// expectWrites compares the non-GET requests with want. JSON numbers decode
// as float64 and the fake keeps them so, which want must match.
func expectWrites(got []request, want ...request) error {
	if len(got) != len(want) {
		return fmt.Errorf("writes = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Method != want[i].Method || got[i].Path != want[i].Path || !reflect.DeepEqual(got[i].Body, want[i].Body) {
			return fmt.Errorf("write %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	return nil
}
