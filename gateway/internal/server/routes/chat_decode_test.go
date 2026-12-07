package routes

import (
	"encoding/json"
	"reflect"
	"testing"
)

func decodeChatRequestStdlib(body []byte) (openAIChatRequest, error) {
	var req openAIChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return req, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return req, nil
	}
	for k, v := range raw {
		if knownChatField(k) {
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err != nil {
			continue
		}
		if req.Extra == nil {
			req.Extra = make(map[string]any, 4)
		}
		req.Extra[k] = val
	}
	return req, nil
}

func TestDecodeChatRequest_SameResultAsTheStandardDecoder(t *testing.T) {
	bodies := []string{
		`{"model":"m","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"m","stream":true,"max_tokens":512,"temperature":0,"top_p":0.95,"stop":["\n\n","END"],"models":["a","b"],
		  "messages":[{"role":"system","content":"sys"},{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA","detail":"high"}}]},
		  {"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}}]},
		  {"role":"tool","tool_call_id":"call_1","name":"f","content":"{\"ok\":true}"}]}`,
		`{"model":"m","messages":[{"role":"user","content":"x"}],"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object","properties":{"n":{"type":"integer","minimum":1.5e3}},"required":["n"]}}}],"tool_choice":{"type":"function","function":{"name":"f"}}}`,
		`{"model":"m","messages":[{"role":"user","content":"x"}],"tool_choice":"auto","reasoning_effort":"high","thinking":{"type":"enabled","budget_tokens":2048},"top_k":40,"frequency_penalty":-0.5,"seed":12345678901,"response_format":{"type":"json_schema","json_schema":{"name":"s","schema":{"type":"object"}}},"metadata":null,"user":"u-1","n":1,"logit_bias":{"50256":-100}}`,
		`{"Model":"m","MESSAGES":[{"Role":"user","Content":"case"}],"Stream":true}`,
		`{"model":"m","messages":[{"role":"user","content":"unicode é 漢字   😀 \"quoted\" \\ back"}],"x":"é"}`,
		`{"model":"m","messages":[{"role":"user","content":"dup"}],"model":"second","extra":1,"extra":2}`,
		`{"model":"m","messages":[],"stream":false,"max_tokens":null,"temperature":null}`,
		`  {"model" : "m" , "messages" : [ {"role":"user","content":"spaces"} ] , "foo" : [1, 2.5, -3e-2, true, false, null] }  `,
		`{"model":"m","messages":[{"role":"user","content":{"weird":"object"}}],"nested":{"a":{"b":{"c":[{"d":1}]}}}}`,
		"{\"model\":\"m\",\"messages\":[{\"role\":\"user\",\"content\":\"bad \xff utf8\"}],\"k\":\"v \xfe\"}",
	}
	for i, b := range bodies {
		want, wantErr := decodeChatRequestStdlib([]byte(b))
		got, gotErr := decodeChatRequest([]byte(b))
		if (wantErr == nil) != (gotErr == nil) {
			t.Fatalf("body %d: error differs: stdlib %v, new %v", i, wantErr, gotErr)
		}
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("body %d differs:\nstdlib %#v\nnew    %#v", i, want, got)
		}
	}
}

func TestDecodeChatRequest_RefusesWhatTheStandardDecoderRefuses(t *testing.T) {
	for _, b := range []string{``, `{`, `[]`, `{"model":1,"messages":[]}`, `{"model":"m","messages":"no"}`, `{"model":"m","stream":"yes"}`, `{"model":"m",}`, `null`} {
		_, wantErr := decodeChatRequestStdlib([]byte(b))
		_, gotErr := decodeChatRequest([]byte(b))
		if (wantErr == nil) != (gotErr == nil) {
			t.Fatalf("%q: stdlib err %v, new err %v", b, wantErr, gotErr)
		}
	}
}
