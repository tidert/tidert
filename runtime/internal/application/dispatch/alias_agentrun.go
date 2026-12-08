package dispatch

import "github.com/fluxrt/fluxrt/runtime/pkg/harness"

// Moved to github.com/fluxrt/fluxrt/runtime/pkg/harness; these names keep the callers compiling unchanged.
type PipelineSource = harness.PipelineSource
type ToolPipeline = harness.ToolPipeline

var CallStart = harness.CallStart
var WithCallStart = harness.WithCallStart
