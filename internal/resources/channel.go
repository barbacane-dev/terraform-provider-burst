package resources

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/engine"
)

// channelHooks archive a channel on destroy, or delete it when
// delete_on_destroy is true.
func channelHooks() *engine.Hooks {
	return &engine.Hooks{
		Attributes: map[string]schema.Attribute{
			"delete_on_destroy": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Delete the channel and its messages on destroy, instead of archiving it. " +
					"Defaults to `false`.",
			},
		},
		Defaults: map[string]attr.Value{"delete_on_destroy": types.BoolValue(false)},
		Delete: func(ctx context.Context, c *engine.Call) error {
			if v, ok := c.Values["delete_on_destroy"].(types.Bool); ok && v.ValueBool() {
				_, err := c.Client.Do(ctx, c.Resource.Delete.Method, c.Path, nil)
				return err
			}
			id, _ := c.Values["id"].(types.String)
			p, err := client.ExpandPath(c.Resource.Update.Path, map[string]string{c.Resource.IDParam: id.ValueString()})
			if err != nil {
				return err
			}
			_, err = c.Client.Do(ctx, http.MethodPatch, p, map[string]any{"isArchived": true})
			return err
		},
	}
}
