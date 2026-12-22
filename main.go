// Command terraform-provider-burst is the OpenTofu and Terraform provider for
// Burst.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/barbacane-dev/terraform-provider-burst/internal/provider"
)

//go:generate go tool tfplugindocs generate --provider-name burst

// version is set by the release build.
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run with support for debuggers such as delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.opentofu.org/barbacane-dev/burst",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
