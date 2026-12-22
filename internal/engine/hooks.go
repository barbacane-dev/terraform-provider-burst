package engine

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/descriptor"
)

// Hooks is the hand-written part of a resource's lifecycle. A nil function
// keeps the generic behaviour.
type Hooks struct {
	// Attributes are added to the schema. They are never sent to the API:
	// their values are kept from the plan, and from state on read.
	Attributes map[string]schema.Attribute
	// Defaults are the values of Attributes after an import.
	Defaults map[string]attr.Value

	// Create sends the create request and returns the object Burst returns.
	// body holds the planned values of the writable attributes. It may set
	// the values of Attributes in c.Values, which go to state.
	Create func(ctx context.Context, c *Call, body map[string]any) (map[string]any, error)
	// Delete removes the object.
	Delete func(ctx context.Context, c *Call) error
	// ModifyPlan runs after the generic plan modifiers.
	ModifyPlan func(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse)
}

// Call is what a hook works with.
type Call struct {
	Client   *client.Client
	Resource *descriptor.Resource
	Path     string                // collection path for Create, object path for Delete
	Values   map[string]attr.Value // planned values for Create, state for Delete
}
