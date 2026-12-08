package toolcall

import "testing"

func TestKimiTokens(t *testing.T) {
	content := "Parfait, je lance la connexion à votre Google Agenda. 🗓️<|tool_calls_section_begin|><|tool_call_begin|>functions.request_connection:0<|tool_call_argument_begin|>{\"connector\": \"google_calendar\", \"reason\": \"Pour consulter vos disponibilités\"}<|tool_call_end|><|tool_calls_section_end|>"
	res := Extract(content)
	if !res.Matched() || len(res.Calls) != 1 {
		t.Fatalf("got %+v", res)
	}
	c := res.Calls[0]
	if c.Name != "request_connection" || c.Arguments["connector"] != "google_calendar" {
		t.Fatalf("call = %+v", c)
	}
	if res.Cleaned != "Parfait, je lance la connexion à votre Google Agenda. 🗓️" {
		t.Fatalf("the raw tokens must never reach the user: %q", res.Cleaned)
	}

	two := "<|tool_calls_section_begin|><|tool_call_begin|>functions.context_builder__ask_user:0<|tool_call_argument_begin|>{\"question\":\"Votre prénom ?\"}<|tool_call_end|><|tool_call_begin|>functions.get_cart:1<|tool_call_argument_begin|>{}<|tool_call_end|><|tool_calls_section_end|>"
	res = Extract(two)
	if len(res.Calls) != 2 || res.Calls[0].Name != "context_builder__ask_user" || res.Calls[1].Name != "get_cart" || res.Cleaned != "" {
		t.Fatalf("got %+v", res)
	}

	if res := Extract("Une réponse normale, sans outil."); res.Matched() {
		t.Fatalf("plain text must not match: %+v", res)
	}
}

func TestFunctionTagMissingBracket(t *testing.T) {
	content := "Très volontiers ! Dites-moi quelle tâche.<tool_call><function=context_builder__ask_user</parameter><parameter=choices>[\"Météo\", \"Autre chose\"]</parameter><parameter=question>Quelle petite tâche ?</parameter></function></tool_call>"
	res := Extract(content)
	if !res.Matched() || len(res.Calls) != 1 || res.Calls[0].Name != "context_builder__ask_user" {
		t.Fatalf("got %+v", res)
	}
	if res.Calls[0].Arguments["question"] != "Quelle petite tâche ?" {
		t.Fatalf("args = %+v", res.Calls[0].Arguments)
	}
	if res.Cleaned != "Très volontiers ! Dites-moi quelle tâche." {
		t.Fatalf("cleaned = %q", res.Cleaned)
	}
}
