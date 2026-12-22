package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
)

// TestSchemas loads every schema through the protocol server, which
// rejects an invalid one, such as a default on a non-computed attribute.
func TestSchemas(t *testing.T) {
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("%s: %s: %s", d.Severity, d.Summary, d.Detail)
	}
	var resources, dataSources []string
	for name := range resp.ResourceSchemas {
		resources = append(resources, name)
	}
	for name := range resp.DataSourceSchemas {
		dataSources = append(dataSources, name)
	}
	sort.Strings(resources)
	sort.Strings(dataSources)
	wantResources := "burst_api_key burst_bot burst_channel burst_channel_group_binding burst_channel_member burst_custom_emoji burst_user_role burst_webhook"
	if got := strings.Join(resources, " "); got != wantResources {
		t.Errorf("resources = %s\nwant        %s", got, wantResources)
	}
	if got := strings.Join(dataSources, " "); got != "burst_channel burst_user" {
		t.Errorf("data sources = %s", got)
	}
}

func TestCheckVersion(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		warn   string
	}{
		{"same", 200, `{"version":"0.3.0","apiVersion":"0.1.0"}`, ""},
		{"patch differs", 200, `{"version":"0.3.1","apiVersion":"0.1.4"}`, ""},
		{"minor differs before 1.0", 200, `{"version":"0.4.0","apiVersion":"0.2.0"}`, "Burst API version differs"},
		{"major differs", 200, `{"version":"2.0.0","apiVersion":"1.0.0"}`, "Burst API version differs"},
		{"no endpoint", 404, `{"title":"Not Found","status":404}`, "Burst version unknown"},
		{"server error", 500, `{}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			cl, err := client.New(client.Config{URL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			diags := checkVersion(context.Background(), cl, srv.URL)
			got := ""
			if len(diags) > 0 {
				got = diags[0].Summary()
			}
			if got != c.warn || diags.HasError() {
				t.Fatalf("diagnostics = %v, want warning %q", diags, c.warn)
			}
		})
	}
}
