package runtime

import "github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

// Moved to github.com/fluxrt/fluxrt/runtime/internal/application/agentrun; these names keep the callers compiling unchanged.
const DefaultOneShotTimeout = agentrun.DefaultOneShotTimeout

type AgentResult = agentrun.AgentResult
type AppSecretLookup = agentrun.AppSecretLookup
type BackgroundNotification = agentrun.BackgroundNotification
type BackgroundNotifier = agentrun.BackgroundNotifier
type CredentialResolver = agentrun.CredentialResolver
type EmergencyCompactor = agentrun.EmergencyCompactor
type HookSource = agentrun.HookSource
type MediaGenerator = agentrun.MediaGenerator
type OneShotInvokeRequest = agentrun.OneShotInvokeRequest
type OneShotInvokeResult = agentrun.OneShotInvokeResult
type OneShotInvoker = agentrun.OneShotInvoker
type PathPolicySource = agentrun.PathPolicySource
type Recorder = agentrun.Recorder
type Runner = agentrun.Runner
type SkillContent = agentrun.SkillContent
type SubAgentSpec = agentrun.SubAgentSpec
type ToolDispatcher = agentrun.ToolDispatcher
type ToolInvocation = agentrun.ToolInvocation
type ToolOutcome = agentrun.ToolOutcome
type ToolSpecLookup = agentrun.ToolSpecLookup
type TurnInput = agentrun.TurnInput
type TurnResult = agentrun.TurnResult

var ErrOneShotAppNotFound = agentrun.ErrOneShotAppNotFound
var ErrOneShotDepthExceeded = agentrun.ErrOneShotDepthExceeded
var ErrOneShotInputInvalid = agentrun.ErrOneShotInputInvalid
var ErrOneShotInputRequired = agentrun.ErrOneShotInputRequired
var ErrOneShotInputUnsupported = agentrun.ErrOneShotInputUnsupported
var ErrOneShotNotOneShotMode = agentrun.ErrOneShotNotOneShotMode
var ErrOneShotOutputSchemaMismatch = agentrun.ErrOneShotOutputSchemaMismatch
var ErrTurnSafetyCutoff = agentrun.ErrTurnSafetyCutoff
var NewAgentRunID = agentrun.NewAgentRunID
var PingTurnKeepalive = agentrun.PingTurnKeepalive
var RecorderFromContext = agentrun.RecorderFromContext
var WithRecorder = agentrun.WithRecorder
var WithTurnKeepalive = agentrun.WithTurnKeepalive

type BlobLoader = agentrun.BlobLoader
