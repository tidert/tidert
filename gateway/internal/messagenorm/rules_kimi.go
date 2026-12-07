package messagenorm

import (
	"strconv"
	"strings"
)

func matchKimi(model string) bool {
	return strings.Contains(strings.ToLower(model), "kimi")
}

func kimiToolCallName(tc map[string]any) string {
	fn, _ := tc["function"].(map[string]any)
	name, _ := fn["name"].(string)
	return name
}

func kimiToolCallID(name string, index int) string {
	return "functions." + name + ":" + strconv.Itoa(index)
}

var ruleKimiToolCallIDs = Rule{
	Name: "kimi_tool_call_ids",
	Applies: func(req *Request) bool {
		index := 0
		for i := range req.Messages {
			for _, tc := range req.Messages[i].ToolCalls {
				id, _ := tc["id"].(string)
				if id != kimiToolCallID(kimiToolCallName(tc), index) {
					return true
				}
				index++
			}
		}
		return false
	},
	Apply: func(req *Request) {
		renamed := make(map[string]string)
		index := 0
		for i := range req.Messages {
			m := &req.Messages[i]
			for _, tc := range m.ToolCalls {
				old, _ := tc["id"].(string)
				id := kimiToolCallID(kimiToolCallName(tc), index)
				index++
				tc["id"] = id
				renamed[old] = id
			}
			if m.Role == "tool" {
				if id, ok := renamed[m.ToolCallID]; ok {
					m.ToolCallID = id
				}
			}
		}
	},
}
