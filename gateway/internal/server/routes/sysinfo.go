package routes

import (
	"os"
	"runtime"
	"sync"
	"time"
)

func processPID() int { return os.Getpid() }

func rssMB() any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	v := float64(mem.Alloc) / 1024.0 / 1024.0
	v = roundN(v, 1)
	return v
}

var (
	cpuMu     sync.Mutex
	cpuLastAt time.Time
	cpuLastNS int64
)

func cpuPercent() any {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	now := time.Now()
	if cpuLastAt.IsZero() {
		cpuLastAt = now
		cpuLastNS = sumGoroutineCPUNS()
		return 0.0
	}
	elapsedNS := now.Sub(cpuLastAt).Nanoseconds()
	curNS := sumGoroutineCPUNS()
	deltaNS := curNS - cpuLastNS
	cpuLastAt = now
	cpuLastNS = curNS
	if elapsedNS <= 0 {
		return 0.0
	}
	pct := float64(deltaNS) / float64(elapsedNS) * 100.0 / float64(runtime.NumCPU())
	if pct < 0 {
		pct = 0
	}
	return roundN(pct, 1)
}

func sumGoroutineCPUNS() int64 {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return int64(mem.PauseTotalNs)
}
