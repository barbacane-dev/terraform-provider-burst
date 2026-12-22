package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

var (
	_ datasource.DataSourceWithConfigure        = (*DataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*DataSource)(nil)
)

// DataSource serves one descriptor as a Terraform data source.
type DataSource struct {
	desc   *descriptor.Resource
	client *client.Client
	types  map[string]attr.Type
}

// NewDataSource returns a constructor for the data source of d.
func NewDataSource(d *descriptor.Resource) func() datasource.DataSource {
	return func() datasource.DataSource {
		ds := &DataSource{desc: d, types: map[string]attr.Type{}}
		for name, a := range dataSourceSchema(d).Attributes {
			ds.types[name] = a.GetType()
		}
		return ds
	}
}

// Metadata implements datasource.DataSource.
func (ds *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + ds.desc.Name
}

// Schema implements datasource.DataSource.
func (ds *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dataSourceSchema(ds.desc)
}

// ConfigValidators implements datasource.DataSourceWithConfigValidators.
func (ds *DataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	if len(ds.desc.Lookup) == 0 {
		return nil
	}
	exprs := []path.Expression{path.MatchRoot("id")}
	for _, l := range ds.desc.Lookup {
		exprs = append(exprs, path.MatchRoot(l))
	}
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(exprs...)}
}

// Configure implements datasource.DataSourceWithConfigure.
func (ds *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	ds.client = c
}

// Read implements datasource.DataSource.
func (ds *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !configured(ds.client, &resp.Diagnostics) {
		return
	}
	var cfg types.Object
	if resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...); resp.Diagnostics.HasError() {
		return
	}
	values := cfg.Attributes()
	params := map[string]string{}
	for _, p := range ds.desc.Parents {
		params[p.Param] = stringOf(ctx, values[p.Attribute])
	}

	var obj map[string]any
	var err error
	if id := stringOf(ctx, values["id"]); id != "" {
		params[ds.desc.IDParam] = id
		var objectPath string
		if objectPath, err = client.ExpandPath(ds.desc.Read.Path, params); err == nil {
			obj, err = ds.client.Do(ctx, http.MethodGet, objectPath, nil)
		}
	} else {
		obj, err = ds.find(ctx, values)
	}
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Cannot read burst_%s", ds.desc.Name), err.Error())
		return
	}

	out := map[string]attr.Value{}
	for name := range ds.types {
		out[name] = nil
	}
	for i := range ds.desc.Attributes {
		a := &ds.desc.Attributes[i]
		if _, served := ds.types[a.Name]; !served {
			continue
		}
		raw, present := obj[a.JSON]
		if a.JSON == "" || !present && ds.isParent(a.Name) {
			out[a.Name] = values[a.Name]
			continue
		}
		v, err := fromJSON(a.Type, raw)
		if err != nil {
			resp.Diagnostics.AddError(fmt.Sprintf("Cannot read burst_%s response", ds.desc.Name), fmt.Sprintf("%s: %v", a.JSON, err))
			return
		}
		out[a.Name] = v
	}
	id, _ := obj[ds.desc.IDField].(string)
	out["id"] = types.StringValue(id)
	state, d := types.ObjectValue(ds.types, out)
	if resp.Diagnostics.Append(d...); d.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// find pages through the list operation for the one object whose lookup
// attribute equals the configured value.
func (ds *DataSource) find(ctx context.Context, values map[string]attr.Value) (map[string]any, error) {
	var field, want string
	for _, l := range ds.desc.Lookup {
		if v := stringOf(ctx, values[l]); v != "" {
			field, want = ds.desc.Attribute(l).JSON, v
			break
		}
	}
	if field == "" {
		return nil, fmt.Errorf("set id or one of %s", strings.Join(ds.desc.Lookup, ", "))
	}
	var matches []map[string]any
	cursor := ""
	for page := 0; ; page++ {
		if page > 10000 {
			return nil, fmt.Errorf("%s returned more pages than expected", ds.desc.List.Path)
		}
		p := ds.desc.List.Path
		if cursor != "" {
			p += "?cursor=" + url.QueryEscape(cursor)
		}
		resp, err := ds.client.Do(ctx, http.MethodGet, p, nil)
		if err != nil {
			return nil, err
		}
		items, _ := resp["items"].([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m[field] == want {
				matches = append(matches, m)
			}
		}
		next, _ := resp["cursor"].(string)
		if !ds.desc.List.Paged || next == "" || next == cursor {
			break
		}
		cursor = next
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no %s has %s %q", noun(ds.desc), field, want)
	case 1:
		return matches[0], nil
	}
	return nil, fmt.Errorf("%d objects have %s %q; look it up by id", len(matches), field, want)
}

func (ds *DataSource) isParent(name string) bool {
	for _, p := range ds.desc.Parents {
		if p.Attribute == name {
			return true
		}
	}
	return false
}
