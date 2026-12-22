// Package provider is the burst provider: its configuration, and the
// resources and data sources it serves.
package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/resources"
)

var _ provider.Provider = (*burstProvider)(nil)

// New returns the provider constructor for a release version.
func New(v string) func() provider.Provider {
	return func() provider.Provider { return &burstProvider{version: v} }
}

type burstProvider struct {
	version string
}

type config struct {
	URL    types.String `tfsdk:"url"`
	APIKey types.String `tfsdk:"api_key"`
	Token  types.String `tfsdk:"token"`
}

func (p *burstProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "burst"
	resp.Version = p.version
}

func (p *burstProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Burst workspace: channels, memberships, group bindings, webhooks, bots, " +
			"API keys and custom emoji.",
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Root URL of the Burst instance, such as `https://chat.example.com`. Defaults to `BURST_URL`.",
			},
			"api_key": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "API key of a bot with the `admin` role. Set this or `token`. " +
					"With neither set, the provider reads `BURST_API_KEY` or `BURST_TOKEN`.",
			},
			"token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "Bearer token from the identity provider, for an account with the `admin` role. " +
					"Set this or `api_key`. With neither set, the provider reads `BURST_API_KEY` or `BURST_TOKEN`.",
			},
		},
	}
}

func (p *burstProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg config
	if resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...); resp.Diagnostics.HasError() {
		return
	}
	if cfg.URL.IsUnknown() || cfg.APIKey.IsUnknown() || cfg.Token.IsUnknown() {
		// Values another resource has yet to produce: Terraform configures
		// the provider again once they are known.
		return
	}
	url := valueOr(cfg.URL, "BURST_URL")
	// Credentials come from the configuration, or else from the
	// environment, never one from each.
	apiKey, token := cfg.APIKey.ValueString(), cfg.Token.ValueString()
	if apiKey == "" && token == "" {
		apiKey, token = os.Getenv("BURST_API_KEY"), os.Getenv("BURST_TOKEN")
	}

	if url == "" {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Missing Burst URL", "Set url, or BURST_URL.")
	}
	switch {
	case apiKey == "" && token == "":
		resp.Diagnostics.AddError("Missing credentials", "Set api_key or token, or BURST_API_KEY or BURST_TOKEN.")
	case apiKey != "" && token != "":
		resp.Diagnostics.AddError("Conflicting credentials", "Set api_key or token, not both (or BURST_API_KEY or BURST_TOKEN, not both).")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	credential := apiKey
	if credential == "" {
		credential = token
	}
	c, err := client.New(client.Config{
		URL:        url,
		Credential: credential,
		UserAgent:  "terraform-provider-burst/" + p.version,
		Timeout:    30 * time.Second,
		MaxRetries: 5,
	})
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Invalid Burst URL", err.Error())
		return
	}
	resp.Diagnostics.Append(checkVersion(ctx, c, url)...)
	resp.ResourceData = c
	resp.DataSourceData = c
}

func (p *burstProvider) Resources(context.Context) []func() resource.Resource {
	rs, err := resources.Resources()
	if err != nil {
		// A descriptor without its hooks is a build mistake that the unit
		// tests catch; the provider cannot serve such a resource.
		panic(err)
	}
	return rs
}

func (p *burstProvider) DataSources(context.Context) []func() datasource.DataSource {
	return resources.DataSources()
}

func valueOr(v types.String, env string) string {
	if !v.IsNull() && v.ValueString() != "" {
		return v.ValueString()
	}
	return os.Getenv(env)
}

// checkVersion warns when the server serves an API other than the one the
// provider was generated from. Pre-1.0, a minor version can break.
func checkVersion(ctx context.Context, c *client.Client, url string) diag.Diagnostics {
	var diags diag.Diagnostics
	got, err := c.API.GetVersionWithResponse(ctx)
	if err == nil {
		err = client.Check(http.MethodGet, "/api/version", got.StatusCode(), got.Body)
	}
	if client.IsNotFound(err) {
		diags.AddWarning("Burst version unknown",
			fmt.Sprintf("%s does not serve /api/version, so it predates API %s, which this provider was generated for. "+
				"Resources it lacks will fail.", url, resources.APIVersion))
		return diags
	}
	if err != nil || got.JSON200 == nil {
		// The resources report a server that cannot be reached; a version
		// check that fails for that reason adds nothing.
		return diags
	}
	server, err1 := version.NewVersion(got.JSON200.ApiVersion)
	built, err2 := version.NewVersion(resources.APIVersion)
	if err1 != nil || err2 != nil {
		return diags
	}
	sv, bv := server.Segments(), built.Segments()
	compatible := sv[0] == bv[0] && (sv[0] > 0 || sv[1] == bv[1])
	if !compatible {
		diags.AddWarning("Burst API version differs",
			fmt.Sprintf("%s runs Burst %s, which serves API %s; this provider was generated for API %s. "+
				"Use a provider release made for that API.", url, got.JSON200.Version, got.JSON200.ApiVersion, resources.APIVersion))
	}
	return diags
}
