// Package internal implements the workflow-plugin-compute-service plugin.
package internal

import (
	sdk "github.com/GoCodeAlone/workflow/plugin/external/sdk"
)

// Version is set at build time via -ldflags
// "-X github.com/GoCodeAlone/workflow-plugin-compute-service/internal.Version=X.Y.Z".
var Version = "0.0.0"

// ComputeServicePlugin exposes service/node-service runtime adapter metadata.
type ComputeServicePlugin struct{}

// NewPlugin returns a new plugin instance. main.go calls sdk.Serve(NewPlugin()).
func NewPlugin() sdk.PluginProvider {
	return &ComputeServicePlugin{}
}

// Manifest returns plugin metadata used by the workflow engine for discovery.
func (p *ComputeServicePlugin) Manifest() sdk.PluginManifest {
	return sdk.PluginManifest{
		Name:        "workflow-plugin-compute-service",
		Version:     Version,
		Author:      "GoCodeAlone",
		Description: "Public service and node-service runtime adapter plugin for Workflow Compute.",
	}
}
