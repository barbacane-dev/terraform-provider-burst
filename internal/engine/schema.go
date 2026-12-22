package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

// noun names the resource in descriptions: channel_group_binding becomes
// "channel group binding".
func noun(r *descriptor.Resource) string { return strings.ReplaceAll(r.Name, "_", " ") }

func idDescription(r *descriptor.Resource) string {
	if r.Composite() {
		parts := make([]string, 0, len(r.Parents)+1)
		for _, p := range r.Parents {
			parts = append(parts, "`"+p.Attribute+"`")
		}
		parts = append(parts, "`"+r.IDAttribute()+"`")
		return fmt.Sprintf("%s, joined with `/`.", strings.Join(parts, " and "))
	}
	return fmt.Sprintf("The ID of the %s.", noun(r))
}

// attrDescription completes the spec's description with what a reader of
// the provider's documentation needs: accepted values, default, replacement.
func attrDescription(r *descriptor.Resource, a *descriptor.Attribute, resource bool) string {
	parts := []string{}
	d := a.Description
	if !resource && a.ReadDescription != "" {
		d = a.ReadDescription
	}
	if d != "" {
		if !strings.HasSuffix(d, ".") {
			d += "."
		}
		parts = append(parts, d)
	}
	if resource && a.Mode != descriptor.Computed {
		if len(a.Enum) > 0 {
			parts = append(parts, "One of `"+strings.Join(a.Enum, "`, `")+"`.")
		}
		if a.Default != nil {
			parts = append(parts, fmt.Sprintf("Defaults to `%v`.", a.Default))
		}
		if a.ForceNew {
			parts = append(parts, fmt.Sprintf("Changing it replaces the %s.", noun(r)))
		}
	}
	if resource && a.CreateOnly {
		parts = append(parts, "Returned once, when the object is created.")
	}
	return strings.Join(parts, " ")
}

// resourceSchema builds a resource's schema from its descriptor and hooks.
func resourceSchema(r *descriptor.Resource, h *Hooks) schema.Schema {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: idDescription(r),
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
	}
	for i := range r.Attributes {
		a := &r.Attributes[i]
		attrs[a.Name] = resourceAttribute(r, a)
	}
	if h != nil {
		for name, a := range h.Attributes {
			attrs[name] = a
		}
	}
	return schema.Schema{MarkdownDescription: r.Description, Attributes: attrs}
}

func resourceAttribute(r *descriptor.Resource, a *descriptor.Attribute) schema.Attribute {
	required := a.Mode == descriptor.Required
	optional := a.Mode == descriptor.Optional
	computed := a.Mode != descriptor.Required
	keep := a.Mode == descriptor.Computed && !a.Volatile || optional && a.Default == nil
	desc := attrDescription(r, a, true)

	switch a.Type {
	case descriptor.Bool:
		var mods []planmodifier.Bool
		if keep {
			mods = append(mods, boolplanmodifier.UseStateForUnknown())
		}
		if a.ForceNew {
			mods = append(mods, boolplanmodifier.RequiresReplace())
		}
		attr := schema.BoolAttribute{
			Required: required, Optional: optional, Computed: computed,
			Sensitive: a.Sensitive, MarkdownDescription: desc, PlanModifiers: mods,
		}
		if b, ok := a.Default.(bool); ok {
			attr.Default = booldefault.StaticBool(b)
		}
		return attr
	case descriptor.Int:
		var mods []planmodifier.Int64
		if keep {
			mods = append(mods, int64planmodifier.UseStateForUnknown())
		}
		if a.ForceNew {
			mods = append(mods, int64planmodifier.RequiresReplace())
		}
		return schema.Int64Attribute{
			Required: required, Optional: optional, Computed: computed,
			Sensitive: a.Sensitive, MarkdownDescription: desc, PlanModifiers: mods,
		}
	default:
		var mods []planmodifier.String
		if keep {
			mods = append(mods, stringplanmodifier.UseStateForUnknown())
		}
		if a.ForceNew {
			mods = append(mods, stringplanmodifier.RequiresReplace())
		}
		attr := schema.StringAttribute{
			Required: required, Optional: optional, Computed: computed,
			Sensitive: a.Sensitive, MarkdownDescription: desc, PlanModifiers: mods,
		}
		if a.Type == descriptor.DateTime {
			attr.CustomType = DateTimeType{}
		} else if a.Mode != descriptor.Computed {
			attr.Validators = stringValidators(a)
		}
		if s, ok := a.Default.(string); ok {
			attr.Default = stringdefault.StaticString(s)
		}
		return attr
	}
}

func stringValidators(a *descriptor.Attribute) []validator.String {
	var out []validator.String
	if len(a.Enum) > 0 {
		out = append(out, stringvalidator.OneOf(a.Enum...))
	}
	switch {
	case a.MinLength > 0 && a.MaxLength > 0:
		out = append(out, stringvalidator.LengthBetween(a.MinLength, a.MaxLength))
	case a.MinLength > 0:
		out = append(out, stringvalidator.LengthAtLeast(a.MinLength))
	case a.MaxLength > 0:
		out = append(out, stringvalidator.LengthAtMost(a.MaxLength))
	}
	if a.Pattern != "" {
		if re, err := regexp.Compile(a.Pattern); err == nil {
			out = append(out, stringvalidator.RegexMatches(re, "must match "+a.Pattern))
		}
	}
	return out
}

// dataSourceSchema builds a data source's schema: every attribute is read
// from Burst, and the object is found by id or by one lookup attribute.
func dataSourceSchema(r *descriptor.Resource) dschema.Schema {
	lookup := len(r.Lookup) > 0
	attrs := map[string]dschema.Attribute{
		"id": dschema.StringAttribute{
			Required:            !lookup,
			Optional:            lookup,
			Computed:            lookup,
			MarkdownDescription: idDescription(r),
		},
	}
	for i := range r.Attributes {
		a := &r.Attributes[i]
		if a.CreateOnly {
			continue
		}
		isParent := false
		for _, p := range r.Parents {
			isParent = isParent || p.Attribute == a.Name
		}
		isLookup := false
		for _, l := range r.Lookup {
			isLookup = isLookup || l == a.Name
		}
		desc := attrDescription(r, a, false)
		switch a.Type {
		case descriptor.Bool:
			attrs[a.Name] = dschema.BoolAttribute{Computed: true, Sensitive: a.Sensitive, MarkdownDescription: desc}
		case descriptor.Int:
			attrs[a.Name] = dschema.Int64Attribute{Computed: true, Sensitive: a.Sensitive, MarkdownDescription: desc}
		default:
			s := dschema.StringAttribute{
				Required:            isParent,
				Optional:            isLookup,
				Computed:            !isParent,
				Sensitive:           a.Sensitive,
				MarkdownDescription: desc,
			}
			if a.Type == descriptor.DateTime {
				s.CustomType = DateTimeType{}
			}
			attrs[a.Name] = s
		}
	}
	return dschema.Schema{MarkdownDescription: r.DataSourceDescription, Attributes: attrs}
}
