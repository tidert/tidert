package background

import (
	"strings"
	"sync"
)

const maxLiveLog = 64 << 10

type liveLog struct {
	mu  sync.Mutex
	buf []byte
}

func (l *liveLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if len(l.buf) > 2*maxLiveLog {
		l.buf = append([]byte(nil), l.buf[len(l.buf)-maxLiveLog:]...)
	}
	return len(p), nil
}

func (l *liveLog) tail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) > maxLiveLog {
		return string(l.buf[len(l.buf)-maxLiveLog:])
	}
	return string(l.buf)
}

func (l *liveLog) tailLines(n int) string {
	full := l.tail()
	if n <= 0 || full == "" {
		return full
	}
	full = strings.TrimRight(full, "\n")
	lines := strings.Split(full, "\n")
	if len(lines) <= n {
		return full
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}
