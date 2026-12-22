// Command burstgen writes the resource descriptors the provider serves from
// the Burst OpenAPI spec and api/resources.yaml.
//
//	go run ./tools/burstgen -spec api/burst-api.yaml -overlay api/resources.yaml -out internal/resources/zz_generated.go
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	spec := flag.String("spec", "api/burst-api.yaml", "OpenAPI spec")
	overlay := flag.String("overlay", "api/resources.yaml", "provider settings per resource")
	out := flag.String("out", "internal/resources/zz_generated.go", "Go file to write")
	pkg := flag.String("package", "resources", "package of the Go file")
	flag.Parse()

	if err := run(*spec, *overlay, *out, *pkg); err != nil {
		fmt.Fprintln(os.Stderr, "burstgen:", err)
		os.Exit(1)
	}
}

func run(specPath, overlayPath, outPath, pkg string) error {
	specBytes, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	overlayBytes, err := os.ReadFile(overlayPath)
	if err != nil {
		return err
	}
	ov, err := parseOverlay(overlayBytes)
	if err != nil {
		return fmt.Errorf("%s: %w", overlayPath, err)
	}
	apiVersion, resources, err := extract(specBytes, ov)
	if err != nil {
		return fmt.Errorf("%s: %w", specPath, err)
	}
	src, err := emit(pkg, apiVersion, resources)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, src, 0o644)
}
