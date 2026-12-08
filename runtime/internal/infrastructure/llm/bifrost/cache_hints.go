package bifrost

import (
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

const recapSentinel = "<recap>"

func isVolatileRecap(m *llm.ChatMessage) bool {
	return m.Role == "system" && strings.Contains(m.Content, recapSentinel)
}

var ephemeralCC = &llm.CacheControl{Type: "ephemeral"}

const (
	recentTurnsKeptUncached = 2
	deepAnchorThreshold     = 10
)

func markStablePrefixCacheable(req *llm.ChatRequest) int {
	if req == nil || len(req.Messages) == 0 {
		return 0
	}

	used := 0

	lastSysIdx := -1
	for i := range req.Messages {
		if req.Messages[i].Role == "system" && !isVolatileRecap(&req.Messages[i]) {
			lastSysIdx = i
		}
	}
	if lastSysIdx >= 0 {
		markMessageCacheable(&req.Messages[lastSysIdx])
		used++
	}

	if n := len(req.Tools); n > 0 {
		req.Tools[n-1].CacheControl = ephemeralCC
		used++
	}

	if used < 4 && len(req.Messages) > recentTurnsKeptUncached+1 {
		anchor := len(req.Messages) - 1 - recentTurnsKeptUncached
		if anchor > lastSysIdx {
			markMessageCacheable(&req.Messages[anchor])
			used++
		}
	}

	if used < 4 && len(req.Messages) > deepAnchorThreshold {
		anchor3 := len(req.Messages) - 1 - recentTurnsKeptUncached
		midStart := lastSysIdx + 1
		if midStart < 0 {
			midStart = 0
		}
		mid := midStart + (anchor3-midStart)/2
		if mid > lastSysIdx && mid < anchor3 {
			markMessageCacheable(&req.Messages[mid])
			used++
		}
	}

	return used
}

func markMessageCacheable(m *llm.ChatMessage) {
	if m == nil || isVolatileRecap(m) {
		return
	}
	if n := len(m.Parts); n > 0 {
		m.Parts[n-1].CacheControl = ephemeralCC
		return
	}
	m.CacheControl = ephemeralCC
}

func needsContentBlocks(m *llm.ChatMessage) bool {
	if m == nil {
		return false
	}
	if m.CacheControl != nil {
		return true
	}
	for i := range m.Parts {
		if m.Parts[i].CacheControl != nil {
			return true
		}
	}
	return len(m.Parts) > 0
}
