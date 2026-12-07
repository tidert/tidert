package cgjail

import (
	"os"
	"strconv"
	"strings"
)

const (
	JailsEnv    = "FLUXRT_CGROUP_JAILS"
	LimitsEnv   = "FLUXRT_CGROUP_LIMITS"
	EnvelopeEnv = "FLUXRT_CGROUP_ENVELOPE"
	RequiredEnv = "FLUXRT_CGROUP_REQUIRED"
	cgroupFS    = "/sys/fs/cgroup"
)

type Limits struct {
	MemoryBytes int64
	CPUs        float64
	Pids        int64
}

var DefaultCommand = Limits{MemoryBytes: 2 << 30, CPUs: 2, Pids: 512}

func ParseLimits(spec string, base Limits) Limits {
	l := base
	for _, f := range strings.Fields(spec) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		switch k {
		case "memory":
			if n, err := parseBytes(v); err == nil && n > 0 {
				l.MemoryBytes = n
			}
		case "cpus":
			if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
				l.CPUs = n
			}
		case "pids":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				l.Pids = n
			}
		}
	}
	return l
}

func parseBytes(v string) (int64, error) {
	v = strings.TrimSpace(strings.ToUpper(v))
	mult := int64(1)
	for suffix, m := range map[string]int64{"K": 1 << 10, "M": 1 << 20, "G": 1 << 30} {
		if strings.HasSuffix(v, suffix) {
			mult, v = m, strings.TrimSuffix(v, suffix)
			break
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n * mult, err
}

func JailsDir() string { return os.Getenv(JailsEnv) }

func CommandLimits() Limits { return ParseLimits(os.Getenv(LimitsEnv), DefaultCommand) }

func Envelope() Limits { return ParseLimits(os.Getenv(EnvelopeEnv), DefaultEnvelope()) }
