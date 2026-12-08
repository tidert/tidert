package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

const repeatLimit = 3

var repeatExempt = []string{"check_agent", "wait", "background", "sleep", "poll", "status"}

func repeatKeyOf(tc llm.ChatToolCall) string {
	low := strings.ToLower(tc.Name)
	for _, x := range repeatExempt {
		if strings.Contains(low, x) {
			return ""
		}
	}
	args, err := json.Marshal(tc.Arguments)
	if err != nil {
		return ""
	}
	return tc.Name + "\x00" + string(args)
}

func resultFingerprint(o ToolOutcome) string {
	b, _ := json.Marshal(struct {
		S string
		E string
		P any
	}{o.Status, o.Error, o.Parts})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func repeatedCallError(n int) string {
	return fmt.Sprintf("Not run: you already made this exact call %d times in this turn and it returned the same thing every time. Running it again will not change the answer. Use what you already have, try a different approach, or finish and say plainly what is missing.", n)
}
