package dispatch

import "github.com/tidert/tidert/runtime/pkg/harness"

// Moved to github.com/tidert/tidert/runtime/pkg/harness; these names keep the callers compiling unchanged.
type PipelineSource = harness.PipelineSource
type ToolPipeline = harness.ToolPipeline

var CallStart = harness.CallStart
var WithCallStart = harness.WithCallStart
