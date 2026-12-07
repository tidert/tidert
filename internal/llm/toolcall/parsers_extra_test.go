package toolcall

import "testing"

func TestReactAction(t *testing.T) {
	in := "Thought: I should look it up.\nAction: web.search\nAction Input: {\"query\": \"fluxrt\"}\nObservation:"
	r := Extract(in)
	if r.Format != "react_action" {
		t.Fatalf("format=%q", r.Format)
	}
	if len(r.Calls) != 1 || r.Calls[0].Name != "web.search" {
		t.Fatalf("calls=%+v", r.Calls)
	}
	if r.Calls[0].Arguments["query"] != "fluxrt" {
		t.Fatalf("args=%v", r.Calls[0].Arguments)
	}
}

func TestReactArgumentsAlias(t *testing.T) {
	in := "Action: fileRead\nArguments: {\"filePath\":\"/tmp/a.ts\"}"
	r := Extract(in)
	if !r.Matched() || r.Calls[0].Name != "fileRead" {
		t.Fatalf("calls=%+v format=%q", r.Calls, r.Format)
	}
}

func TestQwenSpecial(t *testing.T) {
	in := "ok\n✿FUNCTION✿filesystem.read\n✿ARGS✿{\"path\": \"/tmp/x\"}\n✿RESULT✿"
	r := Extract(in)
	if r.Format != "qwen_special" {
		t.Fatalf("format=%q", r.Format)
	}
	if len(r.Calls) != 1 || r.Calls[0].Name != "filesystem.read" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestLlamaPythonTag(t *testing.T) {
	in := "Sure.<|python_tag|>{\"name\": \"filesystem.ls\", \"parameters\": {\"path\": \".\"}}"
	r := Extract(in)
	if r.Format != "llama_python_tag" {
		t.Fatalf("format=%q", r.Format)
	}
	if len(r.Calls) != 1 || r.Calls[0].Name != "filesystem.ls" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestBracketToolCalls(t *testing.T) {
	in := "Hi\n[TOOL_CALLS][{\"name\":\"grep\",\"arguments\":{\"pattern\":\"foo\"}}]"
	r := Extract(in)
	if r.Format != "bracket_tool_calls" {
		t.Fatalf("format=%q", r.Format)
	}
	if len(r.Calls) != 1 || r.Calls[0].Name != "grep" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestCalledToolsLog(t *testing.T) {
	in := `● [Called tools: fileRead({"filePath":"/tmp/a.ts"}), glob_search({"pattern":"*.ts"})]`
	r := Extract(in)
	if r.Format != "called_tools_log" {
		t.Fatalf("format=%q", r.Format)
	}
	if len(r.Calls) != 2 {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestNamedToolXML(t *testing.T) {
	in := `<tool name="filesystem.read">{"path":"/etc/hosts"}</tool>`
	r := Extract(in)
	if r.Format != "named_tool_xml" {
		t.Fatalf("format=%q", r.Format)
	}
	if r.Calls[0].Name != "filesystem.read" || r.Calls[0].Arguments["path"] != "/etc/hosts" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestTagNamedJSON(t *testing.T) {
	in := "Looking:\n<fileRead>{\"filePath\":\"/tmp/a.ts\"}</fileRead>"
	r := Extract(in)
	if r.Format != "tag_named_json" {
		t.Fatalf("format=%q calls=%+v", r.Format, r.Calls)
	}
	if r.Calls[0].Name != "fileRead" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestPythonicList(t *testing.T) {
	in := `[filesystem.read(path="/tmp/x"), web_search(query="hi")]`
	r := Extract(in)
	if r.Format != "pythonic" {
		t.Fatalf("format=%q", r.Format)
	}
	if len(r.Calls) != 2 {
		t.Fatalf("calls=%+v", r.Calls)
	}
	if r.Calls[0].Arguments["path"] != "/tmp/x" {
		t.Fatalf("args=%v", r.Calls[0].Arguments)
	}
}

func TestPythonicListDirect(t *testing.T) {
	in := `[filesystem.read(path="/tmp/x"), web_search(query="hi")]`
	calls, _, ok := (pythonicCalls{}).Parse(in)
	if !ok || len(calls) != 2 {
		t.Fatalf("direct parse failed: ok=%v calls=%+v", ok, calls)
	}
}

func TestToolNameJSONVariants(t *testing.T) {
	in := `{"tool_name":"bash","arguments":{"command":"ls"}}`
	r := Extract(in)
	if !r.Matched() || r.Calls[0].Name != "bash" {
		t.Fatalf("calls=%+v format=%q", r.Calls, r.Format)
	}
}

func TestToolArgsJSONVariant(t *testing.T) {
	in := `[{"tool":"grep","args":{"pattern":"foo"}}]`
	r := Extract(in)
	if !r.Matched() || r.Calls[0].Name != "grep" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestClaudeToolUseJSON(t *testing.T) {
	in := `{"type":"tool_use","name":"fileRead","input":{"filePath":"/tmp/a.ts"}}`
	r := Extract(in)
	if !r.Matched() || r.Calls[0].Name != "fileRead" {
		t.Fatalf("calls=%+v", r.Calls)
	}
	if r.Calls[0].Arguments["filePath"] != "/tmp/a.ts" {
		t.Fatalf("args=%v", r.Calls[0].Arguments)
	}
}

func TestOpenAIResponsesFunctionCall(t *testing.T) {
	in := `{"type":"function_call","name":"fileRead","arguments":"{\"filePath\":\"/tmp/a.ts\"}"}`
	r := Extract(in)
	if !r.Matched() || r.Calls[0].Name != "fileRead" {
		t.Fatalf("calls=%+v", r.Calls)
	}
}

func TestToolcallTagJSON(t *testing.T) {
	in := `<toolcall>{"name":"web.fetch","arguments":{"url":"https://x"}}</toolcall>`
	r := Extract(in)
	if r.Format != "toolcall_tag_json" {
		t.Fatalf("format=%q", r.Format)
	}
}

func TestGLMExecute(t *testing.T) {
	in := "execute: filesystem.read\nargs: {\"path\": \".\"}"
	r := Extract(in)
	if r.Format != "glm_execute" {
		t.Fatalf("format=%q calls=%+v", r.Format, r.Calls)
	}
}

func TestPlainProseStillSafe(t *testing.T) {
	in := "The Action: movie was great. print(hello) is a tutorial example."
	r := Extract(in)
	if r.Matched() {
		t.Fatalf("plain prose wrongly matched: %+v format=%q", r.Calls, r.Format)
	}
}
