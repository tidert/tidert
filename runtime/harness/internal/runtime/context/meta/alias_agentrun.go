package meta

import "github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

// Moved to github.com/fluxrt/fluxrt/runtime/internal/application/agentrun; these names keep the callers compiling unchanged.
type AgentDirectoryEntry = agentrun.AgentDirectoryEntry
type AgentManager = agentrun.AgentManager
type AgentMessenger = agentrun.AgentMessenger
type AgentSessionInfo = agentrun.AgentSessionInfo
type AgentSnapshot = agentrun.AgentSnapshot
type AgentSpawnRequest = agentrun.AgentSpawnRequest
type AskUserBridge = agentrun.AskUserBridge
type AskUserRequest = agentrun.AskUserRequest
type BackgroundManager = agentrun.BackgroundManager
type BackgroundStatus = agentrun.BackgroundStatus
type ClientToolBridge = agentrun.ClientToolBridge
type ClientToolRequest = agentrun.ClientToolRequest
type ClientToolResult = agentrun.ClientToolResult
type EventWaiter = agentrun.EventWaiter
type FileRef = agentrun.FileRef
type FunctionBridge = agentrun.FunctionBridge
type FunctionRequest = agentrun.FunctionRequest
type FunctionResult = agentrun.FunctionResult
type ItemRef = agentrun.ItemRef
type KnowledgeHit = agentrun.KnowledgeHit
type KnowledgeSearcher = agentrun.KnowledgeSearcher
type LaunchRequest = agentrun.LaunchRequest
type ModeSwitcher = agentrun.ModeSwitcher
type SkillEntry = agentrun.SkillEntry
type SkillLoader = agentrun.SkillLoader
type SwitchedMode = agentrun.SwitchedMode

var FairMerge = agentrun.FairMerge
