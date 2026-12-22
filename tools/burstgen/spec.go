package main

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	yaml "github.com/pb33f/go-yaml"
	"github.com/pb33f/libopenapi"
	"github.com/pb33f/libopenapi/datamodel/high/base"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"

	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

const extension = "x-burst-resource"

var roles = []string{"create", "read", "update", "delete", "list"}

// operation is one marked operation of the spec.
type operation struct {
	op     *v3.Operation
	method string
	path   string
	params []*v3.Parameter // path-level and operation-level parameters
}

// object is a JSON object schema flattened over allOf.
type object struct {
	props    map[string]*base.Schema
	order    []string
	required []string
}

func (o *object) has(name string) bool {
	if o == nil {
		return false
	}
	_, ok := o.props[name]
	return ok
}

func (o *object) get(name string) *base.Schema {
	if o == nil {
		return nil
	}
	return o.props[name]
}

var pathParam = regexp.MustCompile(`\{([^}]+)\}`)

// extract reads the spec's marked operations into resource descriptors, in
// name order, and returns them with the spec's info.version.
func extract(spec []byte, ov *overlay) (string, []*descriptor.Resource, error) {
	doc, err := libopenapi.NewDocument(spec)
	if err != nil {
		return "", nil, err
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		return "", nil, err
	}
	m := &model.Model
	if m.Info == nil || m.Info.Version == "" {
		return "", nil, fmt.Errorf("info.version is missing")
	}

	marked := map[string]map[string]*operation{}
	if m.Paths != nil && m.Paths.PathItems != nil {
		for path, item := range m.Paths.PathItems.FromOldest() {
			for method, op := range item.GetOperations().FromOldest() {
				node, ok := op.Extensions.Get(extension)
				if !ok {
					continue
				}
				var mark struct {
					Name      string `yaml:"name"`
					Operation string `yaml:"operation"`
				}
				if err := node.Decode(&mark); err != nil {
					return "", nil, fmt.Errorf("%s %s: %s: %w", method, path, extension, err)
				}
				if mark.Name == "" || !contains(roles, mark.Operation) {
					return "", nil, fmt.Errorf("%s %s: %s needs a name and an operation among %v", method, path, extension, roles)
				}
				if marked[mark.Name] == nil {
					marked[mark.Name] = map[string]*operation{}
				}
				if prev, dup := marked[mark.Name][mark.Operation]; dup {
					return "", nil, fmt.Errorf("%s: two %s operations: %s %s and %s %s", mark.Name, mark.Operation, prev.method, prev.path, method, path)
				}
				params := append(slices.Clone(item.Parameters), op.Parameters...)
				marked[mark.Name][mark.Operation] = &operation{op: op, method: strings.ToUpper(method), path: path, params: params}
			}
		}
	}
	if len(marked) == 0 {
		return "", nil, fmt.Errorf("no operation is marked %s", extension)
	}

	names := make([]string, 0, len(marked))
	for name := range marked {
		names = append(names, name)
	}
	sort.Strings(names)
	for name := range ov.Resources {
		if _, ok := marked[name]; !ok {
			return "", nil, fmt.Errorf("api/resources.yaml names %q, which no operation is marked as", name)
		}
	}

	var out []*descriptor.Resource
	for _, name := range names {
		settings, ok := ov.Resources[name]
		if !ok {
			return "", nil, fmt.Errorf("resource %q is marked in the spec but missing from api/resources.yaml", name)
		}
		r, err := buildResource(name, marked[name], settings)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", name, err)
		}
		if r != nil {
			out = append(out, r)
		}
	}
	return m.Info.Version, out, nil
}

// buildResource returns the descriptor of one resource, or nil when the
// provider serves neither a resource nor a data source for it.
func buildResource(name string, ops map[string]*operation, s resourceSettings) (*descriptor.Resource, error) {
	read := ops["read"]
	if read == nil {
		return nil, fmt.Errorf("no read operation")
	}
	r := &descriptor.Resource{Name: name, Hooks: s.Hooks}
	for role, dst := range map[string]**descriptor.Operation{
		"create": &r.Create, "read": &r.Read, "update": &r.Update, "delete": &r.Delete, "list": &r.List,
	} {
		if o := ops[role]; o != nil {
			*dst = describeOperation(o)
		}
	}
	if s.DataSource != nil {
		r.DataSource = true
		r.DataSourceDescription = clean(s.DataSource.Description)
		if r.DataSourceDescription == "" {
			return nil, fmt.Errorf("data_source needs a description")
		}
	}
	if !r.Managed() && !r.DataSource {
		return nil, nil
	}
	if r.Managed() {
		r.Description = clean(s.Description)
		if r.Description == "" {
			return nil, fmt.Errorf("needs a description in api/resources.yaml")
		}
	}

	params := pathParams(read.path)
	if len(params) == 0 {
		return nil, fmt.Errorf("read path %s names no object", read.path)
	}
	parents, idParam := params[:len(params)-1], params[len(params)-1]
	r.IDParam = idParam
	for role, o := range ops {
		want := parents
		if role != "create" && role != "list" {
			want = params
		}
		if got := pathParams(o.path); !slices.Equal(got, want) {
			return nil, fmt.Errorf("%s path %s takes %v; the read path implies %v", role, o.path, got, want)
		}
	}

	readResp, err := responseObject(read)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	var createReq, createResp, updateReq *object
	if o := ops["create"]; o != nil {
		if createReq, err = requestObject(o); err != nil {
			return nil, fmt.Errorf("create: %w", err)
		}
		if createResp, err = responseObject(o); err != nil {
			return nil, fmt.Errorf("create: %w", err)
		}
	}
	if o := ops["update"]; o != nil {
		if updateReq, err = requestObject(o); err != nil {
			return nil, fmt.Errorf("update: %w", err)
		}
	}

	switch {
	case readResp.has(idParam):
		r.IDField = idParam
	case readResp.has("id"):
		r.IDField = "id"
	default:
		return nil, fmt.Errorf("read response has neither %q nor \"id\"", idParam)
	}

	known := map[string]bool{}
	for _, f := range s.Ignore {
		known[f] = true
	}

	for _, p := range parents {
		attr := descriptor.Attribute{
			Name:     descriptor.SnakeCase(p),
			Type:     descriptor.String,
			Mode:     descriptor.Required,
			ForceNew: true,
		}
		if readResp.has(p) {
			attr.JSON = p
			attr.Description = clean(readResp.get(p).Description)
		}
		if ps := paramSchema(read.params, p); ps != nil {
			applyConstraints(&attr, ps)
			if attr.Description == "" {
				attr.Description = paramDescription(read.params, p)
			}
		}
		r.Parents = append(r.Parents, descriptor.Parent{Param: p, Attribute: attr.Name})
		r.Attributes = append(r.Attributes, attr)
		known[p] = true
	}

	add := func(field string, resp *base.Schema, createOnly bool) error {
		known[field] = true
		if contains(s.Ignore, field) || field == "id" {
			return nil
		}
		attr := descriptor.Attribute{Name: descriptor.SnakeCase(field), JSON: field, CreateOnly: createOnly}
		reqSchema := createReq.get(field)
		if reqSchema == nil {
			reqSchema = updateReq.get(field)
		}
		inCreate, inUpdate := createReq.has(field), updateReq.has(field)
		switch {
		case createOnly:
			attr.Mode = descriptor.Computed
		case inCreate && contains(createReq.required, field):
			attr.Mode = descriptor.Required
		case inCreate || inUpdate:
			attr.Mode = descriptor.Optional
		default:
			attr.Mode = descriptor.Computed
		}
		attr.InCreate, attr.InUpdate = inCreate && !createOnly, inUpdate && !createOnly
		attr.ForceNew = attr.InCreate && !inUpdate
		attr.UpdateRequired = inUpdate && contains(updateReq.required, field)
		typ, err := attrType(resp)
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		attr.Type = typ
		attr.Description = clean(resp.Description)
		if reqSchema != nil {
			applyConstraints(&attr, reqSchema)
			// What the request says of a field describes setting it; the
			// response's wording stays for reading it.
			if d := clean(reqSchema.Description); d != "" && d != attr.Description {
				if attr.Description != "" {
					attr.ReadDescription = attr.Description
				}
				attr.Description = d
			}
			if inCreate && createReq.get(field).Default != nil {
				attr.Default = scalar(createReq.get(field).Default)
			}
		}
		if p, ok := s.Patterns[field]; ok {
			if attr.Mode == descriptor.Computed {
				return fmt.Errorf("patterns: %s is not set in configuration", field)
			}
			attr.Pattern = p
		}
		attr.Sensitive = contains(s.Sensitive, field)
		attr.Volatile = contains(s.Volatile, field)
		if attr.Volatile && attr.Mode != descriptor.Computed {
			return fmt.Errorf("volatile: %s is set in configuration", field)
		}
		r.Attributes = append(r.Attributes, attr)
		return nil
	}

	for _, field := range readResp.order {
		if known[field] {
			continue
		}
		if err := add(field, readResp.props[field], false); err != nil {
			return nil, err
		}
	}
	if createResp != nil {
		for _, field := range createResp.order {
			if known[field] || readResp.has(field) {
				continue
			}
			if err := add(field, createResp.props[field], true); err != nil {
				return nil, err
			}
		}
	}
	for _, req := range []*object{createReq, updateReq} {
		if req == nil {
			continue
		}
		for _, field := range req.order {
			if known[field] {
				continue
			}
			known[field] = true
			if req.props[field].Format == "binary" {
				if !s.Hooks {
					return nil, fmt.Errorf("%s is a file upload: set hooks and write the create by hand", field)
				}
				continue
			}
			if r.Managed() {
				return nil, fmt.Errorf("%s is accepted but never returned, so it cannot be read back; list it in ignore", field)
			}
		}
	}
	if r.Create != nil && r.Create.ContentType != "" && r.Create.ContentType != "application/json" && !s.Hooks {
		return nil, fmt.Errorf("create takes %s: set hooks and write it by hand", r.Create.ContentType)
	}

	for _, list := range [][]string{s.Sensitive, s.Volatile, slices.Collect(mapKeys(s.Patterns))} {
		for _, field := range list {
			if !known[field] || contains(s.Ignore, field) {
				return nil, fmt.Errorf("api/resources.yaml names %q, which the spec does not return", field)
			}
		}
	}
	for _, field := range s.Ignore {
		if !readResp.has(field) && !createReq.has(field) && !updateReq.has(field) && !createResp.has(field) {
			return nil, fmt.Errorf("ignore names %q, which the spec does not have", field)
		}
	}
	if s.DataSource != nil {
		for _, field := range s.DataSource.Lookup {
			if !readResp.has(field) || contains(s.Ignore, field) {
				return nil, fmt.Errorf("lookup %q is not returned by the read operation", field)
			}
			r.Lookup = append(r.Lookup, descriptor.SnakeCase(field))
		}
		if len(r.Lookup) > 0 && (r.List == nil || len(parents) > 0) {
			return nil, fmt.Errorf("lookup needs a list operation over a top-level collection")
		}
	}
	return r, nil
}

func describeOperation(o *operation) *descriptor.Operation {
	d := &descriptor.Operation{ID: o.op.OperationId, Method: o.method, Path: o.path}
	if o.op.RequestBody != nil && o.op.RequestBody.Content != nil {
		for ct := range o.op.RequestBody.Content.KeysFromOldest() {
			d.ContentType = ct
			break
		}
	}
	if o.method == "GET" && hasQueryParam(o.params, "cursor") {
		if resp, err := responseObject(o); err == nil && resp.has("cursor") && resp.has("items") {
			d.Paged = true
		}
	}
	return d
}

func pathParams(path string) []string {
	var out []string
	for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
		out = append(out, m[1])
	}
	return out
}

func hasQueryParam(params []*v3.Parameter, name string) bool {
	for _, p := range params {
		if p.In == "query" && p.Name == name {
			return true
		}
	}
	return false
}

func paramSchema(params []*v3.Parameter, name string) *base.Schema {
	for _, p := range params {
		if p.In == "path" && p.Name == name && p.Schema != nil {
			return p.Schema.Schema()
		}
	}
	return nil
}

func paramDescription(params []*v3.Parameter, name string) string {
	for _, p := range params {
		if p.In == "path" && p.Name == name {
			return clean(p.Description)
		}
	}
	return ""
}

// requestObject returns the request body schema, or nil without a body.
func requestObject(o *operation) (*object, error) {
	if o.op.RequestBody == nil || o.op.RequestBody.Content == nil {
		return nil, nil
	}
	for _, mt := range o.op.RequestBody.Content.FromOldest() {
		if mt.Schema == nil {
			return nil, fmt.Errorf("request body without a schema")
		}
		return flatten(mt.Schema.Schema())
	}
	return nil, nil
}

// responseObject returns the JSON schema of the first 2xx response with a
// body, or nil when no 2xx response has one.
func responseObject(o *operation) (*object, error) {
	if o.op.Responses == nil || o.op.Responses.Codes == nil {
		return nil, nil
	}
	for code, resp := range o.op.Responses.Codes.FromOldest() {
		if !strings.HasPrefix(code, "2") || resp.Content == nil {
			continue
		}
		mt, ok := resp.Content.Get("application/json")
		if !ok || mt.Schema == nil {
			continue
		}
		return flatten(mt.Schema.Schema())
	}
	return nil, nil
}

func flatten(s *base.Schema) (*object, error) {
	if s == nil {
		return nil, fmt.Errorf("schema cannot be built")
	}
	o := &object{props: map[string]*base.Schema{}}
	var walk func(*base.Schema) error
	walk = func(s *base.Schema) error {
		for _, sub := range s.AllOf {
			if err := walk(sub.Schema()); err != nil {
				return err
			}
		}
		if len(s.OneOf) > 0 || len(s.AnyOf) > 0 {
			return fmt.Errorf("oneOf and anyOf are not supported in a resource schema")
		}
		if s.Properties != nil {
			for name, p := range s.Properties.FromOldest() {
				if _, seen := o.props[name]; !seen {
					o.order = append(o.order, name)
				}
				o.props[name] = p.Schema()
			}
		}
		o.required = append(o.required, s.Required...)
		return nil
	}
	return o, walk(s)
}

func attrType(s *base.Schema) (descriptor.Type, error) {
	var types []string
	for _, t := range s.Type {
		if t != "null" {
			types = append(types, t)
		}
	}
	if len(types) != 1 {
		return "", fmt.Errorf("type %v is not supported", s.Type)
	}
	switch types[0] {
	case "string":
		if s.Format == "date-time" {
			return descriptor.DateTime, nil
		}
		return descriptor.String, nil
	case "integer":
		return descriptor.Int, nil
	case "boolean":
		return descriptor.Bool, nil
	}
	return "", fmt.Errorf("type %s is not supported", types[0])
}

func applyConstraints(a *descriptor.Attribute, s *base.Schema) {
	for _, n := range s.Enum {
		if n.Kind == yaml.ScalarNode {
			a.Enum = append(a.Enum, n.Value)
		}
	}
	if s.MinLength != nil {
		a.MinLength = int(*s.MinLength)
	}
	if s.MaxLength != nil {
		a.MaxLength = int(*s.MaxLength)
	}
	if s.Pattern != "" {
		if _, err := regexp.Compile(s.Pattern); err == nil {
			a.Pattern = s.Pattern
		}
	}
}

func scalar(n *yaml.Node) any {
	var v any
	if err := n.Decode(&v); err != nil {
		return nil
	}
	switch v.(type) {
	case string, bool:
		return v
	}
	return nil
}

func clean(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func mapKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !yield(k) {
				return
			}
		}
	}
}
