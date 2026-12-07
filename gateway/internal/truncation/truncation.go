package truncation

type Message struct {
	Role    string
	Content string
	Parts   []ContentPart
	Extra   map[string]any
}

type ContentPart struct {
	Type string
	Text string
	// Raw is a part that is not text (an image, an audio clip, a file), kept
	// whole so it reaches the model as it came.
	Raw map[string]any
}

func CountTokens(model string, msgs []Message) (int, bool) {
	if len(msgs) == 0 {
		return 0, true
	}
	return ExactCount(model, msgs)
}

func CanSkipTokenization(msgs []Message, maxContext int) bool {
	if maxContext <= 0 {
		return true
	}
	totalChars := 0
	threshold := maxContext * 3
	for _, m := range msgs {
		totalChars += len(m.Content)
		for _, p := range m.Parts {
			if p.Text != "" {
				totalChars += len(p.Text)
			} else {
				totalChars += 4000
			}
		}
		if totalChars >= threshold {
			return false
		}
	}
	return true
}

func CheckOverflow(requestTokens, maxContext, maxOutput int) (overflow bool, budget int) {
	if maxContext <= 0 {
		return false, 0
	}
	budget = maxContext - maxOutput
	if budget < 0 {
		budget = 0
	}
	return requestTokens > budget, budget
}

func HeadDrop(msgs []Message, maxInputTokens int, model string) ([]Message, int) {
	if len(msgs) == 0 {
		return msgs, 0
	}
	var systemMsgs, nonSystem []Message
	for _, m := range msgs {
		if m.Role == "system" {
			systemMsgs = append(systemMsgs, m)
		} else {
			nonSystem = append(nonSystem, m)
		}
	}
	if len(nonSystem) == 0 {
		return msgs, 0
	}
	blocks := groupTurnBlocks(nonSystem)
	if len(blocks) == 0 {
		return systemMsgs, len(msgs) - len(systemMsgs)
	}
	sysTokens := 0
	if len(systemMsgs) > 0 {
		n, ok := CountTokens(model, systemMsgs)
		if !ok {
			return msgs, 0
		}
		sysTokens = n
	}
	lastBlock := blocks[len(blocks)-1]
	lastTokens, ok := CountTokens(model, lastBlock)
	if !ok {
		return msgs, 0
	}
	keep := [][]Message{lastBlock}
	remaining := maxInputTokens - sysTokens - lastTokens
	if remaining > 0 {
		for i := len(blocks) - 2; i >= 0; i-- {
			block := blocks[i]
			bt, ok := CountTokens(model, block)
			if !ok {
				break
			}
			if bt > remaining {
				break
			}
			keep = append([][]Message{block}, keep...)
			remaining -= bt
		}
	}
	kept := append([]Message{}, systemMsgs...)
	for _, blk := range keep {
		kept = append(kept, blk...)
	}
	return kept, len(msgs) - len(kept)
}

func groupTurnBlocks(msgs []Message) [][]Message {
	var blocks [][]Message
	i := 0
	for i < len(msgs) {
		m := msgs[i]
		if m.Role == "assistant" {
			_, hasTools := m.Extra["tool_calls"]
			if hasTools {
				block := []Message{m}
				j := i + 1
				for j < len(msgs) && msgs[j].Role == "tool" {
					block = append(block, msgs[j])
					j++
				}
				blocks = append(blocks, block)
				i = j
				continue
			}
		}
		blocks = append(blocks, []Message{m})
		i++
	}
	return blocks
}
