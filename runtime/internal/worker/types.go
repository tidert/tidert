package worker

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"google.golang.org/grpc"
)

type Kind string

type Status int32

const (
	StatusStarting Status = iota
	StatusReady
	StatusRunning
	StatusDraining
	StatusStopped
	StatusFailed
)

func (s Status) String() string {
	switch s {
	case StatusStarting:
		return "starting"
	case StatusReady:
		return "ready"
	case StatusRunning:
		return "running"
	case StatusDraining:
		return "draining"
	case StatusStopped:
		return "stopped"
	case StatusFailed:
		return "failed"
	}
	return "unknown"
}

type Spec struct {
	Kind         Kind
	Binary       string
	Args         []string
	Env          map[string]string
	Count        int
	StartTimeout time.Duration
	StopTimeout  time.Duration
	HealthEvery  time.Duration
	BackoffMin   time.Duration
	BackoffMax   time.Duration
	MaxFailures  int
	StdoutRing   int
}

func (s *Spec) applyDefaults() {
	if s.Count <= 0 {
		s.Count = 1
	}
	if s.StartTimeout <= 0 {
		s.StartTimeout = 10 * time.Second
	}
	if s.StopTimeout <= 0 {
		s.StopTimeout = 10 * time.Second
	}
	if s.HealthEvery <= 0 {
		s.HealthEvery = 5 * time.Second
	}
	if s.BackoffMin <= 0 {
		s.BackoffMin = 500 * time.Millisecond
	}
	if s.BackoffMax <= 0 {
		s.BackoffMax = 30 * time.Second
	}
	if s.MaxFailures < 0 {
		s.MaxFailures = 0
	}
	if s.StdoutRing <= 0 {
		s.StdoutRing = 256
	}
}

type Handle struct {
	ID       string
	Kind     Kind
	PID      int
	Address  string
	Status   Status
	Restarts int
	StartAt  time.Time
}

type Conn interface {
	GRPC() *grpc.ClientConn
	Handle() Handle
	Close() error
}

var (
	ErrNoHealthyWorker = errors.New("worker: no healthy instance available")
	ErrManagerStopped  = errors.New("worker: manager stopped")
	ErrInvalidSpec     = errors.New("worker: invalid spec")
	ErrSpawnFailed     = errors.New("worker: spawn failed")
	ErrStartupTimeout  = errors.New("worker: startup timeout")
	ErrTooManyFailures = errors.New("worker: max consecutive failures exceeded")
	ErrAuthBadSecret   = errors.New("worker: handshake secret mismatch")
)

func generateSecret() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

const EnvSecretKey = "FLUXRT_WORKER_SECRET"

const EnvBindKey = "FLUXRT_WORKER_BIND"

func BindAddrFromEnv() string {
	return envOr(EnvBindKey, "127.0.0.1:0")
}

const HeaderSecret = "x-fluxrt-worker-secret"

const HeaderWorkerKind = "x-fluxrt-worker-kind"

const HeaderRequestID = "x-fluxrt-request-id"

const readyLinePrefix = "FLUXRT_WORKER_READY="

type HandshakeContext struct {
	Secret string
	Kind   Kind
}

func ReadEnvHandshake() (HandshakeContext, error) {
	secret := envOr(EnvSecretKey, "")
	if secret == "" {
		return HandshakeContext{}, ErrAuthBadSecret
	}
	return HandshakeContext{
		Secret: secret,
		Kind:   Kind(envOr("FLUXRT_WORKER_KIND", "unknown")),
	}, nil
}

func envOr(key, def string) string {
	v := getenv(key)
	if v == "" {
		return def
	}
	return v
}
