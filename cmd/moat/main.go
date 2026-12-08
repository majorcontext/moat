package main

import (
	"os"

	"go.majorcontext.com/moat/cmd/moat/cli"
	"go.majorcontext.com/moat/internal/providers"
)

func main() {
	// Register all credential and agent providers.
	providers.RegisterAll()

	// Register CLI commands for agent providers.
	// Must happen after providers.RegisterAll() to ensure all providers are available.
	cli.RegisterProviderCLI()

	if err := cli.Execute(); err != nil {
		os.Exit(1)
	}
}
