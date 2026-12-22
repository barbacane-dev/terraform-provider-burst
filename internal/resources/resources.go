// Package resources is what the provider serves: the generated descriptors,
// the hand-written parts of their lifecycles, and the resources written
// entirely by hand.
package resources

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/barbacane-dev/terraform-provider-burst/internal/engine"
)

//go:generate go run ../../tools/burstgen -spec ../../api/burst-api.yaml -overlay ../../api/resources.yaml -out zz_generated.go

// hooks are the hand-written lifecycle parts, by resource name. A descriptor
// with Hooks set must have an entry.
var hooks = map[string]func() *engine.Hooks{
	"channel":      channelHooks,
	"custom_emoji": customEmojiHooks,
}

// Resources returns the constructors of every resource.
func Resources() ([]func() resource.Resource, error) {
	var out []func() resource.Resource
	for _, d := range Descriptors {
		if !d.Managed() {
			continue
		}
		mk, ok := hooks[d.Name]
		if d.Hooks != ok {
			return nil, fmt.Errorf("burst_%s: the descriptor's hooks setting is %v, but hand-written hooks exist: %v", d.Name, d.Hooks, ok)
		}
		var h *engine.Hooks
		if ok {
			h = mk()
		}
		out = append(out, engine.NewResource(d, h))
	}
	return append(out, NewUserRole), nil
}

// DataSources returns the constructors of every data source.
func DataSources() []func() datasource.DataSource {
	var out []func() datasource.DataSource
	for _, d := range Descriptors {
		if d.DataSource {
			out = append(out, engine.NewDataSource(d))
		}
	}
	return out
}
