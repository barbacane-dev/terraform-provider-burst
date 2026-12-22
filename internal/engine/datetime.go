package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var (
	_ basetypes.StringTypable                    = DateTimeType{}
	_ basetypes.StringValuableWithSemanticEquals = DateTime{}
	_ xattr.ValidateableAttribute                = DateTime{}
)

// DateTimeType is a string holding an RFC 3339 time. Two values that name
// the same instant are equal, whatever their offsets: Burst returns times
// in UTC.
type DateTimeType struct {
	basetypes.StringType
}

// Equal implements attr.Type.
func (t DateTimeType) Equal(o attr.Type) bool {
	_, ok := o.(DateTimeType)
	return ok
}

// String implements attr.Type.
func (t DateTimeType) String() string { return "DateTimeType" }

// ValueFromString implements basetypes.StringTypable.
func (t DateTimeType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return DateTime{StringValue: in}, nil
}

// ValueFromTerraform implements attr.Type.
func (t DateTimeType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	v, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	s, ok := v.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", v)
	}
	return DateTime{StringValue: s}, nil
}

// ValueType implements attr.Type.
func (t DateTimeType) ValueType(context.Context) attr.Value { return DateTime{} }

// DateTime is a value of DateTimeType.
type DateTime struct {
	basetypes.StringValue
}

func newDateTimeNull() DateTime { return DateTime{StringValue: basetypes.NewStringNull()} }

// Type implements attr.Value.
func (v DateTime) Type(context.Context) attr.Type { return DateTimeType{} }

// Equal implements attr.Value.
func (v DateTime) Equal(o attr.Value) bool {
	other, ok := o.(DateTime)
	return ok && v.StringValue.Equal(other.StringValue)
}

// StringSemanticEquals reports whether both values name the same instant.
func (v DateTime) StringSemanticEquals(_ context.Context, nv basetypes.StringValuable) (bool, diag.Diagnostics) {
	other, ok := nv.(DateTime)
	if !ok {
		return false, nil
	}
	a, err1 := time.Parse(time.RFC3339Nano, v.ValueString())
	b, err2 := time.Parse(time.RFC3339Nano, other.ValueString())
	return err1 == nil && err2 == nil && a.Equal(b), nil
}

// ValidateAttribute rejects a configured value that is not an RFC 3339 time.
func (v DateTime) ValidateAttribute(_ context.Context, req xattr.ValidateAttributeRequest, resp *xattr.ValidateAttributeResponse) {
	if v.IsNull() || v.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.RFC3339Nano, v.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid time",
			fmt.Sprintf("%q is not an RFC 3339 time, such as 2030-01-31T12:00:00Z.", v.ValueString()))
	}
}
