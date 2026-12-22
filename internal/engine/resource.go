// Package engine serves any resource descriptor as a Terraform resource and
// data source.
package engine

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

var (
	_ resource.ResourceWithConfigure   = (*Resource)(nil)
	_ resource.ResourceWithImportState = (*Resource)(nil)
	_ resource.ResourceWithModifyPlan  = (*Resource)(nil)
)

// Resource serves one descriptor as a Terraform resource.
type Resource struct {
	desc   *descriptor.Resource
	hooks  *Hooks
	client *client.Client
	types  map[string]attr.Type
}

// NewResource returns a constructor for the resource of d. hooks may be nil.
func NewResource(d *descriptor.Resource, hooks *Hooks) func() resource.Resource {
	if hooks == nil {
		hooks = &Hooks{}
	}
	return func() resource.Resource {
		r := &Resource{desc: d, hooks: hooks, types: map[string]attr.Type{}}
		for name, a := range resourceSchema(d, hooks).Attributes {
			r.types[name] = a.GetType()
		}
		return r
	}
}

// Metadata implements resource.Resource.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.desc.Name
}

// Schema implements resource.Resource.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema(r.desc, r.hooks)
}

// Configure implements resource.ResourceWithConfigure.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	r.client = c
}

// configured reports whether the provider gave the resource a client, and
// adds an error when it did not.
func configured(c *client.Client, diags *diag.Diagnostics) bool {
	if c == nil {
		diags.AddError("Provider not configured",
			"The burst provider's configuration depends on values that are not known yet. "+
				"Apply the resources it depends on first.")
		return false
	}
	return true
}

// ModifyPlan implements resource.ResourceWithModifyPlan.
func (r *Resource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.hooks.ModifyPlan != nil {
		r.hooks.ModifyPlan(ctx, req, resp)
	}
}

// Create implements resource.Resource.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !configured(r.client, &resp.Diagnostics) {
		return
	}
	var plan types.Object
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	values := plan.Attributes()
	collection, err := client.ExpandPath(r.desc.Create.Path, r.parentParams(ctx, values))
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	body, err := r.body(ctx, values, nil, func(a *descriptor.Attribute) bool { return a.InCreate })
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	var obj map[string]any
	if r.hooks.Create != nil {
		obj, err = r.hooks.Create(ctx, &Call{Client: r.client, Resource: r.desc, Path: collection, Values: values}, body)
	} else {
		obj, err = r.client.Do(ctx, r.desc.Create.Method, collection, body)
	}
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Cannot create %s", r.typeName()), err.Error())
		return
	}
	state, err := r.state(ctx, obj, values, values)
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Cannot read the created %s", r.typeName()), err.Error())
		return
	}
	// Save what exists before the follow-up update, so a failure there
	// leaves the object in state rather than orphaned.
	if resp.Diagnostics.Append(resp.State.Set(ctx, state)...); resp.Diagnostics.HasError() {
		return
	}

	// Attributes only the update request accepts are applied by an update
	// right after creation.
	if r.desc.Update == nil {
		return
	}
	followUp, err := r.body(ctx, values, state.Attributes(), func(a *descriptor.Attribute) bool { return a.InUpdate && !a.InCreate })
	if err != nil || len(followUp) == 0 {
		return
	}
	r.update(ctx, state.Attributes(), values, followUp, &resp.State, &resp.Diagnostics)
}

// Read implements resource.Resource.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !configured(r.client, &resp.Diagnostics) {
		return
	}
	var prior types.Object
	if resp.Diagnostics.Append(req.State.Get(ctx, &prior)...); resp.Diagnostics.HasError() {
		return
	}
	values := prior.Attributes()
	objectPath, err := r.objectPath(ctx, r.desc.Read.Path, values)
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Invalid %s state", r.typeName()), err.Error())
		return
	}
	obj, err := r.client.Do(ctx, http.MethodGet, objectPath, nil)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Cannot read %s", r.typeName()), err.Error())
		return
	}
	r.setState(ctx, obj, values, values, &resp.State, &resp.Diagnostics)
}

// Update implements resource.Resource.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !configured(r.client, &resp.Diagnostics) {
		return
	}
	var plan, prior types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var body map[string]any
	if r.desc.Update != nil {
		var err error
		body, err = r.body(ctx, plan.Attributes(), prior.Attributes(), func(a *descriptor.Attribute) bool { return a.InUpdate })
		if err != nil {
			resp.Diagnostics.AddError("Invalid configuration", err.Error())
			return
		}
	}
	r.update(ctx, prior.Attributes(), plan.Attributes(), body, &resp.State, &resp.Diagnostics)
}

// update sends body to the update operation, or reads the object when body
// is empty, and saves the result.
func (r *Resource) update(ctx context.Context, prior, plan map[string]attr.Value, body map[string]any, st stateSetter, diags *diag.Diagnostics) {
	method, tmpl := http.MethodGet, r.desc.Read.Path
	if len(body) > 0 {
		method, tmpl = r.desc.Update.Method, r.desc.Update.Path
		for i := range r.desc.Attributes {
			a := &r.desc.Attributes[i]
			if _, ok := body[a.JSON]; !ok && a.UpdateRequired && set(plan[a.Name]) {
				v, err := toJSON(ctx, plan[a.Name])
				if err != nil {
					diags.AddError("Invalid configuration", err.Error())
					return
				}
				body[a.JSON] = v
			}
		}
	} else {
		body = nil
	}
	objectPath, err := r.objectPath(ctx, tmpl, prior)
	if err != nil {
		diags.AddError(fmt.Sprintf("Invalid %s state", r.typeName()), err.Error())
		return
	}
	obj, err := r.client.Do(ctx, method, objectPath, body)
	if err != nil {
		diags.AddError(fmt.Sprintf("Cannot update %s", r.typeName()), err.Error())
		return
	}
	r.setState(ctx, obj, plan, prior, st, diags)
}

// Delete implements resource.Resource.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !configured(r.client, &resp.Diagnostics) {
		return
	}
	var prior types.Object
	if resp.Diagnostics.Append(req.State.Get(ctx, &prior)...); resp.Diagnostics.HasError() {
		return
	}
	values := prior.Attributes()
	objectPath, err := r.objectPath(ctx, r.desc.Delete.Path, values)
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Invalid %s state", r.typeName()), err.Error())
		return
	}
	if r.hooks.Delete != nil {
		err = r.hooks.Delete(ctx, &Call{Client: r.client, Resource: r.desc, Path: objectPath, Values: values})
	} else {
		_, err = r.client.Do(ctx, r.desc.Delete.Method, objectPath, nil)
	}
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError(fmt.Sprintf("Cannot delete %s", r.typeName()), err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState. The import ID is
// the object's ID, preceded by the IDs of its parents and a slash each.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != len(r.desc.Parents)+1 || contains(parts, "") {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("expected %s, got %q", importFormat(r.desc), req.ID))
		return
	}
	for i, p := range r.desc.Parents {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(p.Attribute), parts[i])...)
	}
	objectID := parts[len(parts)-1]
	if r.desc.Composite() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.desc.IDAttribute()), objectID)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	} else {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), objectID)...)
	}
}

func importFormat(d *descriptor.Resource) string {
	parts := make([]string, 0, len(d.Parents)+1)
	for _, p := range d.Parents {
		parts = append(parts, "<"+p.Attribute+">")
	}
	if d.Composite() {
		parts = append(parts, "<"+d.IDAttribute()+">")
	} else {
		parts = append(parts, "<id>")
	}
	return strings.Join(parts, "/")
}

// body builds a request body from values. With prior set, only attributes
// whose value differs from prior are included. Unknown and null values are
// never sent.
func (r *Resource) body(ctx context.Context, values, prior map[string]attr.Value, include func(*descriptor.Attribute) bool) (map[string]any, error) {
	out := map[string]any{}
	for i := range r.desc.Attributes {
		a := &r.desc.Attributes[i]
		if !include(a) || r.isParent(a.Name) {
			continue
		}
		v := values[a.Name]
		if !set(v) {
			continue
		}
		if prior != nil {
			if pv, ok := prior[a.Name]; ok && v.Equal(pv) {
				continue
			}
		}
		j, err := toJSON(ctx, v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.Name, err)
		}
		out[a.JSON] = j
	}
	return out, nil
}

type stateSetter interface {
	Set(ctx context.Context, val any) diag.Diagnostics
}

func (r *Resource) setState(ctx context.Context, obj map[string]any, keep, prior map[string]attr.Value, st stateSetter, diags *diag.Diagnostics) {
	state, err := r.state(ctx, obj, keep, prior)
	if err != nil {
		diags.AddError(fmt.Sprintf("Cannot read %s response", r.typeName()), err.Error())
		return
	}
	diags.Append(st.Set(ctx, state)...)
}

// state builds the Terraform object from an API object. keep supplies the
// hook attributes, and prior the parents and create-only values the
// response does not carry.
func (r *Resource) state(_ context.Context, obj map[string]any, keep, prior map[string]attr.Value) (types.Object, error) {
	if obj == nil {
		return types.Object{}, fmt.Errorf("empty response")
	}
	values := map[string]attr.Value{}
	for i := range r.desc.Attributes {
		a := &r.desc.Attributes[i]
		raw, present := obj[a.JSON]
		if a.JSON == "" || (!present && (a.CreateOnly || r.isParent(a.Name))) {
			v, ok := prior[a.Name]
			if !ok || v.IsUnknown() {
				v = nullValue(a.Type)
			}
			values[a.Name] = v
			continue
		}
		v, err := fromJSON(a.Type, raw)
		if err != nil {
			return types.Object{}, fmt.Errorf("%s: %w", a.JSON, err)
		}
		values[a.Name] = v
	}

	objectID, ok := obj[r.desc.IDField].(string)
	if !ok || objectID == "" {
		return types.Object{}, fmt.Errorf("response has no %q", r.desc.IDField)
	}
	if r.desc.Composite() {
		parts := make([]string, 0, len(r.desc.Parents)+1)
		for _, p := range r.desc.Parents {
			s, ok := values[p.Attribute].(types.String)
			if !ok || s.ValueString() == "" {
				return types.Object{}, fmt.Errorf("no value for %s", p.Attribute)
			}
			parts = append(parts, s.ValueString())
		}
		values["id"] = types.StringValue(strings.Join(append(parts, objectID), "/"))
	} else {
		values["id"] = types.StringValue(objectID)
	}

	for name, t := range r.types {
		if _, done := values[name]; done {
			continue
		}
		v, ok := keep[name]
		if !ok || v.IsNull() || v.IsUnknown() {
			v = r.hooks.Defaults[name]
		}
		if v == nil {
			nv, err := t.ValueFromTerraform(context.Background(), nullOf(t))
			if err != nil {
				return types.Object{}, err
			}
			v = nv
		}
		values[name] = v
	}
	o, d := types.ObjectValue(r.types, values)
	if d.HasError() {
		return types.Object{}, fmt.Errorf("build state: %v", d)
	}
	return o, nil
}

// parentParams returns the path parameters naming the object's parents.
func (r *Resource) parentParams(ctx context.Context, values map[string]attr.Value) map[string]string {
	params := map[string]string{}
	for _, p := range r.desc.Parents {
		params[p.Param] = stringOf(ctx, values[p.Attribute])
	}
	return params
}

// objectPath fills an object path from state.
func (r *Resource) objectPath(ctx context.Context, tmpl string, values map[string]attr.Value) (string, error) {
	params := r.parentParams(ctx, values)
	params[r.desc.IDParam] = stringOf(ctx, values[r.desc.IDAttribute()])
	return client.ExpandPath(tmpl, params)
}

func (r *Resource) isParent(name string) bool {
	for _, p := range r.desc.Parents {
		if p.Attribute == name {
			return true
		}
	}
	return false
}

func (r *Resource) typeName() string { return "burst_" + r.desc.Name }

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
