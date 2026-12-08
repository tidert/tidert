package dispatch

import "github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

// Moved to github.com/fluxrt/fluxrt/runtime/internal/application/agentrun; these names keep the callers compiling unchanged.
type PipelineSource = agentrun.PipelineSource
type ToolPipeline = agentrun.ToolPipeline

var CallStart = agentrun.CallStart
var WithCallStart = agentrun.WithCallStart
