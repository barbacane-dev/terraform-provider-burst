package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

// nullValue is the null value of an attribute.
func nullValue(t descriptor.Type) attr.Value {
	switch t {
	case descriptor.Int:
		return types.Int64Null()
	case descriptor.Bool:
		return types.BoolNull()
	case descriptor.DateTime:
		return newDateTimeNull()
	default:
		return types.StringNull()
	}
}

// fromJSON converts a decoded JSON value (json.Number for numbers) to a
// Terraform value. A missing or null value is null.
func fromJSON(t descriptor.Type, v any) (attr.Value, error) {
	if v == nil {
		return nullValue(t), nil
	}
	switch t {
	case descriptor.Int:
		n, ok := v.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected a number, got %T", v)
		}
		i, err := n.Int64()
		if err != nil {
			return nil, err
		}
		return types.Int64Value(i), nil
	case descriptor.Bool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected a boolean, got %T", v)
		}
		return types.BoolValue(b), nil
	case descriptor.DateTime:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected a string, got %T", v)
		}
		if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
			return nil, fmt.Errorf("%q is not an RFC 3339 time", s)
		}
		return DateTime{StringValue: types.StringValue(s)}, nil
	default:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected a string, got %T", v)
		}
		return types.StringValue(s), nil
	}
}

// toJSON converts a known, non-null Terraform value to its JSON value.
func toJSON(ctx context.Context, v attr.Value) (any, error) {
	switch v := v.(type) {
	case types.Int64:
		return v.ValueInt64(), nil
	case types.Bool:
		return v.ValueBool(), nil
	case basetypes.StringValuable:
		s, d := v.ToStringValue(ctx)
		if d.HasError() {
			return nil, fmt.Errorf("%v", d)
		}
		return s.ValueString(), nil
	}
	return nil, fmt.Errorf("unsupported value %T", v)
}

// stringOf returns a known string value, or "" when it is null or unknown.
func stringOf(ctx context.Context, v attr.Value) string {
	sv, ok := v.(basetypes.StringValuable)
	if !ok || v.IsNull() || v.IsUnknown() {
		return ""
	}
	s, d := sv.ToStringValue(ctx)
	if d.HasError() {
		return ""
	}
	return s.ValueString()
}

func set(v attr.Value) bool { return v != nil && !v.IsNull() && !v.IsUnknown() }

// nullOf is the null Terraform value of t.
func nullOf(t attr.Type) tftypes.Value {
	return tftypes.NewValue(t.TerraformType(context.Background()), nil)
}
