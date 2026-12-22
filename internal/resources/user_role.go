package resources

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/barbacane-dev/terraform-provider-burst/internal/burstapi"
	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
)

// defaultRole is the role every account starts with.
const defaultRole = burstapi.UpdateAdminUserJSONBodyRoleMember

var roles = []string{
	string(burstapi.UpdateAdminUserJSONBodyRoleAdmin),
	string(burstapi.UpdateAdminUserJSONBodyRoleIntegrator),
	string(burstapi.UpdateAdminUserJSONBodyRoleModerator),
	string(burstapi.UpdateAdminUserJSONBodyRoleMember),
	string(burstapi.UpdateAdminUserJSONBodyRoleGuest),
}

var (
	_ resource.ResourceWithConfigure   = (*userRole)(nil)
	_ resource.ResourceWithImportState = (*userRole)(nil)
)

// userRole manages the instance role of an existing user or bot. Users exist
// from their first sign-in, so the resource never creates one.
type userRole struct {
	client *client.Client
}

// NewUserRole returns the burst_user_role resource.
func NewUserRole() resource.Resource { return &userRole{} }

type userRoleModel struct {
	ID     types.String `tfsdk:"id"`
	UserID types.String `tfsdk:"user_id"`
	Role   types.String `tfsdk:"role"`
}

func (r *userRole) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user_role"
}

func (r *userRole) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The instance role of a user or bot. Where the identity provider sends groups, " +
			"Burst sets a user's role from them at each sign-in, so this resource suits bots and users " +
			"whose identity carries no groups. Destroying it sets the role back to `member`, " +
			"the role every account starts with.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The user's ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"user_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The ID of the user or bot. Changing it replaces the resource.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The role. One of `admin`, `integrator`, `moderator`, `member`, `guest`.",
				Validators:          []validator.String{stringvalidator.OneOf(roles...)},
			},
		},
	}
}

func (r *userRole) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *userRole) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The burst provider's configuration depends on values that are not known yet.")
		return
	}
	var plan userRoleModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	state, err := r.setRole(ctx, plan.UserID.ValueString(), burstapi.UpdateAdminUserJSONBodyRole(plan.Role.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot set the role", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *userRole) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The burst provider's configuration depends on values that are not known yet.")
		return
	}
	var prior userRoleModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &prior)...); resp.Diagnostics.HasError() {
		return
	}
	id := prior.UserID.ValueString()
	if id == "" {
		id = prior.ID.ValueString()
	}
	got, err := r.client.API.GetAdminUserWithResponse(ctx, id)
	if err == nil {
		err = client.Check(http.MethodGet, "/api/admin/users/"+id, got.StatusCode(), got.Body)
	}
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the user", err.Error())
		return
	}
	if got.JSON200 == nil {
		resp.Diagnostics.AddError("Cannot read the user", "the response is not a user")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, modelOf(got.JSON200, id))...)
}

func (r *userRole) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The burst provider's configuration depends on values that are not known yet.")
		return
	}
	var plan userRoleModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	state, err := r.setRole(ctx, plan.UserID.ValueString(), burstapi.UpdateAdminUserJSONBodyRole(plan.Role.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot set the role", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *userRole) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The burst provider's configuration depends on values that are not known yet.")
		return
	}
	var prior userRoleModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &prior)...); resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.setRole(ctx, prior.UserID.ValueString(), defaultRole); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot reset the role", err.Error())
	}
}

// ImportState takes the user's ID.
func (r *userRole) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), req.ID)...)
}

func (r *userRole) setRole(ctx context.Context, userID string, role burstapi.UpdateAdminUserJSONBodyRole) (userRoleModel, error) {
	got, err := r.client.API.UpdateAdminUserWithResponse(ctx, userID, burstapi.UpdateAdminUserJSONRequestBody{Role: &role})
	if err == nil {
		err = client.Check(http.MethodPatch, "/api/admin/users/"+userID, got.StatusCode(), got.Body)
	}
	if err != nil {
		return userRoleModel{}, err
	}
	if got.JSON200 == nil {
		return userRoleModel{}, fmt.Errorf("the response is not a user")
	}
	return modelOf(got.JSON200, userID), nil
}

// modelOf keeps userID as configured: Burst accepts a user ID with or
// without its usr_ prefix.
func modelOf(u *burstapi.AdminUser, userID string) userRoleModel {
	return userRoleModel{
		ID:     types.StringValue(u.Id),
		UserID: types.StringValue(userID),
		Role:   types.StringValue(string(u.Role)),
	}
}
