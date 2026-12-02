// Command terraform-provider-wemanageit is the Terraform provider for
// WeManageIt.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/wemanageit/terraform-provider-wemanageit/internal/provider"
)

var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run with support for debuggers")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/wemanageit/wemanageit",
		Debug:   *debug,
	})
	if err != nil {
		slog.Error("Provider server stopped", "error", err)
		os.Exit(1)
	}
}
