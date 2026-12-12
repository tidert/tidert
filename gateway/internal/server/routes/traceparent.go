package routes

func traceParent(v string) (traceID, parentSpanID string) {
	if len(v) != 55 || v[0:3] != "00-" || v[35] != '-' || v[52] != '-' {
		return "", ""
	}
	traceID, parentSpanID = v[3:35], v[36:52]
	if !lowerHex(traceID) || !lowerHex(parentSpanID) || !lowerHex(v[53:55]) || allZero(traceID) || allZero(parentSpanID) {
		return "", ""
	}
	return traceID, parentSpanID
}

func lowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func allZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}
