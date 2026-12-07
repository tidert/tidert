package policy

func Gate1aModule(inv Invocation, pc PolicyContext) Decision {
	if !inv.Caller.IsLLM() {
		return allow(GateModule)
	}
	if !pc.CanAgentCall(inv.Module, inv.Action) {
		return deny(GateModule, moduleDenial(inv))
	}
	return allow(GateModule)
}

func moduleDenial(inv Invocation) string {
	if inv.Module == "" {
		return "tool " + quoteTool(inv.Action) + " is not one of this agent's tools; do not call it again, use only the tools you were given. " +
			"If the task needs it, tell the user that the agent's creator must add it to the agent"
	}
	return "this agent is not allowed to use " + quoteTool(inv.FQN()) + "; do not call it again. " +
		"If the task needs it, tell the user that the agent's creator must enable the " + quoteTool(inv.Module) + " module (action " + quoteTool(inv.Action) + ") in the agent's manifest"
}

func quoteTool(s string) string {
	if s == "" {
		return "\"(unnamed)\""
	}
	return "\"" + s + "\""
}
