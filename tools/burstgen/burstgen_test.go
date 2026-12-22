package main

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

func generateVendored(t *testing.T) (string, map[string]*descriptor.Resource) {
	t.Helper()
	spec, err := os.ReadFile("../../api/burst-api.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ovBytes, err := os.ReadFile("../../api/resources.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ov, err := parseOverlay(ovBytes)
	if err != nil {
		t.Fatal(err)
	}
	version, list, err := extract(spec, ov)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*descriptor.Resource{}
	for _, r := range list {
		out[r.Name] = r
	}
	return version, out
}

// TestGeneratedFileIsCurrent fails when internal/resources/zz_generated.go
// was not regenerated after a change to the spec, the overlay or burstgen.
func TestGeneratedFileIsCurrent(t *testing.T) {
	spec, _ := os.ReadFile("../../api/burst-api.yaml")
	ovBytes, _ := os.ReadFile("../../api/resources.yaml")
	ov, err := parseOverlay(ovBytes)
	if err != nil {
		t.Fatal(err)
	}
	version, list, err := extract(spec, ov)
	if err != nil {
		t.Fatal(err)
	}
	want, err := emit("resources", version, list)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../internal/resources/zz_generated.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("internal/resources/zz_generated.go is out of date: run go generate ./...")
	}
}

func TestVendoredSpec(t *testing.T) {
	version, rs := generateVendored(t)
	if version == "" {
		t.Fatal("no API version")
	}

	names := make([]string, 0, len(rs))
	for n := range rs {
		names = append(names, n)
	}
	for _, want := range []string{"api_key", "bot", "channel", "channel_group_binding", "channel_member", "custom_emoji", "user", "webhook"} {
		if rs[want] == nil {
			t.Errorf("no descriptor for %s (got %v)", want, names)
		}
	}

	ch := rs["channel"]
	expectAttr(t, ch, "name", descriptor.Attribute{Mode: descriptor.Required, InCreate: true, InUpdate: true})
	expectAttr(t, ch, "slug", descriptor.Attribute{Mode: descriptor.Optional, InCreate: true, ForceNew: true})
	expectAttr(t, ch, "kind", descriptor.Attribute{Mode: descriptor.Optional, InCreate: true, ForceNew: true, Default: "public"})
	expectAttr(t, ch, "is_archived", descriptor.Attribute{Mode: descriptor.Optional, InUpdate: true})
	expectAttr(t, ch, "updated_at", descriptor.Attribute{Mode: descriptor.Computed, Volatile: true})
	if k := ch.Attribute("kind"); !strings.Contains(k.Description, "only by being added") || !strings.Contains(k.ReadDescription, "group_dm") {
		t.Errorf("channel.kind: the request's description is for setting it, the response's for reading it: %q / %q", k.Description, k.ReadDescription)
	}
	if ch.Attribute("unread_count") != nil {
		t.Error("channel: unread_count is ignored but generated")
	}
	if !ch.Hooks || !ch.DataSource || !reflect.DeepEqual(ch.Lookup, []string{"slug", "name"}) || !ch.List.Paged {
		t.Errorf("channel: hooks %v, data source %v, lookup %v, paged list %v", ch.Hooks, ch.DataSource, ch.Lookup, ch.List.Paged)
	}

	m := rs["channel_member"]
	if !m.Composite() || m.IDField != "userId" || m.IDAttribute() != "user_id" || len(m.Parents) != 1 || m.Parents[0].Attribute != "channel_id" {
		t.Errorf("channel_member: composite %v, id field %q, parents %+v", m.Composite(), m.IDField, m.Parents)
	}
	expectAttr(t, m, "user_id", descriptor.Attribute{Mode: descriptor.Required, InCreate: true, ForceNew: true})
	expectAttr(t, m, "role", descriptor.Attribute{Mode: descriptor.Optional, InCreate: true, InUpdate: true, UpdateRequired: true, Default: "member"})
	expectAttr(t, m, "channel_id", descriptor.Attribute{Mode: descriptor.Required, ForceNew: true})

	b := rs["channel_group_binding"]
	if b.Composite() || b.IDField != "id" {
		t.Errorf("channel_group_binding: composite %v, id field %q", b.Composite(), b.IDField)
	}
	if a := b.Attribute("channel_id"); a == nil || a.JSON != "channelId" {
		t.Errorf("channel_group_binding: channel_id should read channelId from the response: %+v", a)
	}

	wh := rs["webhook"]
	expectAttr(t, wh, "token", descriptor.Attribute{Mode: descriptor.Computed, CreateOnly: true, Sensitive: true})
	expectAttr(t, wh, "kind", descriptor.Attribute{Mode: descriptor.Required, InCreate: true, ForceNew: true})
	expectAttr(t, wh, "is_active", descriptor.Attribute{Mode: descriptor.Optional, InUpdate: true})

	k := rs["api_key"]
	if k.Update != nil {
		t.Error("api_key: has an update operation")
	}
	expectAttr(t, k, "name", descriptor.Attribute{Mode: descriptor.Required, InCreate: true, ForceNew: true})
	expectAttr(t, k, "secret", descriptor.Attribute{Mode: descriptor.Computed, CreateOnly: true, Sensitive: true})
	if a := k.Attribute("expires_at"); a == nil || a.Type != descriptor.DateTime {
		t.Errorf("api_key: expires_at should be a time: %+v", a)
	}

	e := rs["custom_emoji"]
	if !e.Hooks || !strings.HasPrefix(e.Create.ContentType, "multipart/") || e.Attribute("image") != nil {
		t.Errorf("custom_emoji: hooks %v, create %q, image attribute %v", e.Hooks, e.Create.ContentType, e.Attribute("image") != nil)
	}
	expectAttr(t, e, "shortcode", descriptor.Attribute{Mode: descriptor.Required, InCreate: true, ForceNew: true})

	bot := rs["bot"]
	if a := bot.Attribute("username"); a == nil || a.Pattern != "^[a-z0-9_-]+$" {
		t.Errorf("bot: username should take the spec's lowercase pattern: %+v", a)
	}

	u := rs["user"]
	if u.Managed() || !u.DataSource || !reflect.DeepEqual(u.Lookup, []string{"username", "email"}) {
		t.Errorf("user: managed %v, data source %v, lookup %v", u.Managed(), u.DataSource, u.Lookup)
	}
}

// expectAttr checks the inferred fields of an attribute that want sets.
func expectAttr(t *testing.T, r *descriptor.Resource, name string, want descriptor.Attribute) {
	t.Helper()
	a := r.Attribute(name)
	if a == nil {
		t.Errorf("%s: no attribute %s", r.Name, name)
		return
	}
	got := descriptor.Attribute{
		Mode: a.Mode, InCreate: a.InCreate, InUpdate: a.InUpdate, ForceNew: a.ForceNew,
		UpdateRequired: a.UpdateRequired, CreateOnly: a.CreateOnly, Sensitive: a.Sensitive,
		Volatile: a.Volatile, Default: a.Default,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s.%s = %+v, want %+v", r.Name, name, got, want)
	}
}

const miniSpec = `openapi: 3.2.0
info: {title: t, version: 1.2.3}
paths:
  /api/things:
    post:
      operationId: createThing
      x-burst-resource: {name: thing, operation: create}
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [name]
              properties:
                name: {type: string}
                EXTRA_CREATE
      responses:
        "201":
          description: created
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Thing"}
  /api/things/{thingId}:
    READ
    delete:
      operationId: deleteThing
      x-burst-resource: {name: thing, operation: delete}
      parameters:
        - {name: thingId, in: path, required: true, schema: {type: string}}
      responses:
        "204": {description: gone}
components:
  schemas:
    Thing:
      type: object
      required: [id, name]
      properties:
        id: {type: string}
        name: {type: string}
        EXTRA_RESPONSE
`

const readOp = `get:
      operationId: getThing
      x-burst-resource: {name: thing, operation: read}
      parameters:
        - {name: thingId, in: path, required: true, schema: {type: string}}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Thing"}`

func mini(read, extraCreate, extraResponse string) []byte {
	s := strings.NewReplacer("READ", read, "EXTRA_CREATE", extraCreate, "EXTRA_RESPONSE", extraResponse).Replace(miniSpec)
	return []byte(s)
}

func TestErrors(t *testing.T) {
	plain := &overlay{Resources: map[string]resourceSettings{"thing": {Description: "A thing."}}}
	cases := []struct {
		name    string
		spec    []byte
		ov      *overlay
		wantErr string
	}{
		{"no read", mini("", "", ""), plain, "no read operation"},
		{"not in overlay", mini(readOp, "", ""), &overlay{Resources: map[string]resourceSettings{}}, "missing from api/resources.yaml"},
		{"unknown in overlay", mini(readOp, "", ""), &overlay{Resources: map[string]resourceSettings{"thing": {Description: "A thing."}, "other": {}}}, `names "other"`},
		{"no description", mini(readOp, "", ""), &overlay{Resources: map[string]resourceSettings{"thing": {}}}, "needs a description"},
		{"field not returned", mini(readOp, "secret: {type: string}", ""), plain, "secret is accepted but never returned"},
		{"upload without hooks", mini(readOp, "file: {type: string, format: binary}", ""), plain, "file upload"},
		{"unsupported type", mini(readOp, "", "tags: {type: array, items: {type: string}}"), plain, "tags: type array is not supported"},
		{"sensitive unknown", mini(readOp, "", ""), &overlay{Resources: map[string]resourceSettings{"thing": {Description: "A thing.", Sensitive: []string{"nope"}}}}, `names "nope"`},
		{"volatile configurable", mini(readOp, "", ""), &overlay{Resources: map[string]resourceSettings{"thing": {Description: "A thing.", Volatile: []string{"name"}}}}, "volatile: name is set in configuration"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := extract(c.spec, c.ov)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}

	// A pattern in the overlay replaces the spec's.
	patterned := &overlay{Resources: map[string]resourceSettings{"thing": {Description: "A thing.", Patterns: map[string]string{"name": "^[a-z]+$"}}}}
	if _, rs, err := extract(mini(readOp, "", ""), patterned); err != nil || rs[0].Attribute("name").Pattern != "^[a-z]+$" {
		t.Fatalf("patterns: %v", err)
	}

	// The same spec with the unsupported field ignored generates.
	ignored := &overlay{Resources: map[string]resourceSettings{"thing": {Description: "A thing.", Ignore: []string{"tags"}}}}
	if _, rs, err := extract(mini(readOp, "", "tags: {type: array, items: {type: string}}"), ignored); err != nil || len(rs) != 1 {
		t.Fatalf("ignore: %v, %d resources", err, len(rs))
	}
}
