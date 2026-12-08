package turn

type repeatState struct {
	result string
	same   int
}

func (t *Turn) SameResults(key string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.repeats[key].same
}

func (t *Turn) NoteResult(key, result string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.repeats == nil {
		t.repeats = map[string]repeatState{}
	}
	s := t.repeats[key]
	if s.same > 0 && s.result == result {
		s.same++
	} else {
		s = repeatState{result: result, same: 1}
	}
	t.repeats[key] = s
}
