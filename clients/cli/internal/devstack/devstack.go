package devstack

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultLocalModel = "127.0.0.1:11434"
	RuntimePort       = 8000
	GatewayPort       = 8002
	loopback          = "127.0.0.1"
)

type Paths struct {
	Root    string
	Secrets string
	Runtime string
	Gateway string
	Logs    string
}

func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".tide", "dev"), nil
}

func PathsAt(root string) Paths {
	return Paths{
		Root:    root,
		Secrets: filepath.Join(root, "secrets"),
		Runtime: filepath.Join(root, "runtime"),
		Gateway: filepath.Join(root, "gateway"),
		Logs:    filepath.Join(root, "logs"),
	}
}

func (p Paths) StateFile() string     { return filepath.Join(p.Root, "dev.json") }
func (p Paths) RuntimeConfig() string { return filepath.Join(p.Runtime, "config.yaml") }
func (p Paths) SigningKey() string    { return filepath.Join(p.Runtime, "gateway-signing-key.pem") }
func (p Paths) DatabaseFile() string  { return p.secret("gateway-database-url") }

func GatewayDatabase(p Paths) (string, error) {
	file := p.DatabaseFile()
	st, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "sqlite:" + filepath.Join(p.Gateway, "gateway.db"), nil
	}
	if err != nil {
		return "", err
	}
	if st.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		return "", fmt.Errorf("%s can be read by other users of this machine (mode %o): run chmod 600 %s", file, st.Mode().Perm(), file)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	dsn := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return "", fmt.Errorf("%s holds no Postgres address: delete it to go back to SQLite", file)
	}
	return dsn, nil
}

func DescribeDatabase(dsn string) string {
	if strings.HasPrefix(dsn, "sqlite:") {
		return "SQLite"
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return "Postgres"
	}
	return "Postgres on " + u.Host + u.Path
}

func (p Paths) secret(name string) string {
	return filepath.Join(p.Secrets, name)
}

type Secrets struct {
	AdminKey   string
	MasterKey  string
	InstanceID string
}

func Prepare(p Paths) (Secrets, error) {
	for _, d := range []string{p.Root, p.Secrets, p.Runtime, p.Gateway, p.Logs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return Secrets{}, err
		}
		if err := privateDir(d); err != nil {
			return Secrets{}, err
		}
	}
	var s Secrets
	var err error
	if s.AdminKey, err = secretFile(p.secret("admin.key")); err != nil {
		return s, err
	}
	if s.MasterKey, err = secretFile(p.secret("master.key")); err != nil {
		return s, err
	}
	if s.InstanceID, err = secretFile(p.secret("instance.id")); err != nil {
		return s, err
	}
	return s, nil
}

func privateDir(dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if st.Mode().Perm()&0o077 != 0 && !windows() {
		return fmt.Errorf("%s can be read by other users of this machine (mode %o): run chmod 700 %s", dir, st.Mode().Perm(), dir)
	}
	return nil
}

func secretFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		v := hex.EncodeToString(buf)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			return secretFile(path)
		}
		if err != nil {
			return "", err
		}
		if _, err := f.WriteString(v); err != nil {
			_ = f.Close()
			return "", err
		}
		return v, f.Close()
	}
	if err != nil {
		return "", err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Mode().Perm()&0o077 != 0 && !windows() {
		return "", fmt.Errorf("%s can be read by other users of this machine (mode %o): run chmod 600 %s", path, st.Mode().Perm(), path)
	}
	v := strings.TrimSpace(string(raw))
	if len(v) < 32 {
		return "", fmt.Errorf("%s is too short to be a key made by tide dev", path)
	}
	return v, nil
}

type Port struct {
	Port      int
	Preferred int
}

func (p Port) Moved() bool { return p.Port != p.Preferred }

func FreePort(preferred int) (Port, error) {
	if l, err := net.Listen("tcp", net.JoinHostPort(loopback, strconv.Itoa(preferred))); err == nil {
		_ = l.Close()
		return Port{Port: preferred, Preferred: preferred}, nil
	}
	l, err := net.Listen("tcp", net.JoinHostPort(loopback, "0"))
	if err != nil {
		return Port{}, err
	}
	defer l.Close()
	return Port{Port: l.Addr().(*net.TCPAddr).Port, Preferred: preferred}, nil
}

func URL(port int) string { return "http://" + net.JoinHostPort(loopback, strconv.Itoa(port)) }

func RuntimeConfigYAML(p Paths, runtimePort, gatewayPort int) []byte {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return []byte(fmt.Sprintf(`server:
  host: %s
  port: %d
  public_base_url: %s
auth:
  enabled: false
  gateway_tokens:
    enabled: true
    key_file: %s
database:
  driver: sqlite
  dsn: %s
workers:
  llm:
    gateway_url: %s
`, q(loopback), runtimePort, q(URL(runtimePort)), q(p.SigningKey()), q(filepath.Join(p.Runtime, "tide.db")), q(URL(gatewayPort))))
}

func childEnv(base []string, extra map[string]string) []string {
	var out []string
	for _, kv := range base {
		if strings.HasPrefix(kv, "TIDE_") {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

func RuntimeEnv(base []string, p Paths) []string {
	return childEnv(base, map[string]string{"TIDE_DATA_DIR": p.Runtime})
}

type LocalServer struct {
	Name string
	Port int
}

var LocalServers = []LocalServer{
	{"Ollama", 11434},
	{"LM Studio", 1234},
	{"llama.cpp", 8080},
	{"vLLM", 8000},
}

type Skipped struct {
	Server LocalServer
	Taken  int
}

func DefaultLocalModels(ownPorts ...int) ([]string, []Skipped) {
	var open []string
	var skipped []Skipped
	for _, srv := range LocalServers {
		if slicesContains(ownPorts, srv.Port) {
			skipped = append(skipped, Skipped{Server: srv, Taken: srv.Port})
			continue
		}
		p := strconv.Itoa(srv.Port)
		open = append(open, net.JoinHostPort(loopback, p), net.JoinHostPort("localhost", p), net.JoinHostPort("::1", p))
	}
	return open, skipped
}

func slicesContains(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func WithoutOwnPorts(models []string, ownPorts ...int) ([]string, []string) {
	var keep, dropped []string
	for _, m := range models {
		_, port, _ := net.SplitHostPort(m)
		n, _ := strconv.Atoi(port)
		if slicesContains(ownPorts, n) {
			dropped = append(dropped, m)
			continue
		}
		keep = append(keep, m)
	}
	return keep, dropped
}

func LocalModels(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, e := range raw {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		host, port, err := net.SplitHostPort(e)
		n, perr := strconv.Atoi(port)
		if err != nil || host == "" || perr != nil || n <= 0 || n > 65535 {
			return nil, fmt.Errorf("--local-model %q: give a host and its port, like %s", e, DefaultLocalModel)
		}
		out = append(out, e)
	}
	return out, nil
}

func GatewayEnv(base []string, p Paths, s Secrets, runtimePort, gatewayPort int, localModels []string, database string) []string {
	issuer := URL(runtimePort)
	issuers, _ := json.Marshal([]map[string]string{{
		"issuer":   issuer,
		"jwks_url": issuer + "/.well-known/jwks.json",
		"audience": "runtime-gateway",
	}})
	return childEnv(base, map[string]string{
		"TIDE_GATEWAY_ADDR":                  net.JoinHostPort(loopback, strconv.Itoa(gatewayPort)),
		"TIDE_GATEWAY_DATABASE_URL":          database,
		"TIDE_GATEWAY_SETUP_DATABASE_FILE":   p.DatabaseFile(),
		"TIDE_GATEWAY_ADMIN_KEY":             s.AdminKey,
		"TIDE_GATEWAY_MASTER_KEY":            s.MasterKey,
		"TIDE_GATEWAY_INSTANCE_ID":           s.InstanceID,
		"TIDE_GATEWAY_AUTH_ISSUERS":          string(issuers),
		"TIDE_GATEWAY_MODAL_PROXY_URL":       "",
		"TIDE_GATEWAY_ALLOWED_PRIVATE_HOSTS": strings.Join(localModels, ","),
		"TIDE_GATEWAY_TRACES_CONTENT":        "true",
	})
}

var client = &http.Client{
	Timeout: 3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func getJSON(ctx context.Context, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", url, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

var ErrNotOurs = errors.New("another program answers on this port")

func GatewayIsOurs(ctx context.Context, gatewayPort int, s Secrets) error {
	var h struct {
		Status   string `json:"status"`
		Instance string `json:"instance"`
	}
	if err := getJSON(ctx, URL(gatewayPort)+"/healthz", &h); err != nil {
		return err
	}
	if h.Status != "ok" || h.Instance != s.InstanceID {
		return ErrNotOurs
	}
	return nil
}

func RuntimeIsOurs(ctx context.Context, runtimePort int, p Paths) error {
	want, err := publicPoint(p.SigningKey())
	if err != nil {
		return err
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := getJSON(ctx, URL(runtimePort)+"/.well-known/jwks.json", &set); err != nil {
		return err
	}
	for _, k := range set.Keys {
		if k.Kty == "EC" && k.Crv == "P-256" && k.X+"."+k.Y == want {
			return nil
		}
	}
	return ErrNotOurs
}

func publicPoint(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return "", fmt.Errorf("%s is not a PEM key", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return "", fmt.Errorf("%s is not an EC key", path)
	}
	pt, err := key.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	if len(pt) != 65 || pt[0] != 4 {
		return "", fmt.Errorf("%s is not a P-256 key", path)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(pt[1:33]) + "." + enc.EncodeToString(pt[33:]), nil
}

func SignInLink(ctx context.Context, gatewayPort int, s Secrets) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, URL(gatewayPort)+"/admin/local-sign-in/codes", bytes.NewReader(nil))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.AdminKey)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("the gateway refused a sign-in code (%d)", resp.StatusCode)
	}
	var out struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil || out.Code == "" {
		return "", errors.New("the gateway sent no sign-in code")
	}
	return URL(gatewayPort) + "/dashboard/#code=" + out.Code, nil
}

type State struct {
	RuntimePort   int `json:"runtime_port"`
	GatewayPort   int `json:"gateway_port"`
	RuntimePID    int `json:"runtime_pid"`
	GatewayPID    int `json:"gateway_pid"`
	SupervisorPID int `json:"supervisor_pid"`
}

func WriteState(p Paths, st State) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.StateFile() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.StateFile())
}

func ReadState(p Paths) (State, bool) {
	raw, err := os.ReadFile(p.StateFile())
	if err != nil {
		return State{}, false
	}
	var st State
	if json.Unmarshal(raw, &st) != nil || st.RuntimePort <= 0 || st.GatewayPort <= 0 {
		return State{}, false
	}
	return st, true
}

func RemoveState(p Paths) { _ = os.Remove(p.StateFile()) }

func Running(ctx context.Context, p Paths, s Secrets) (State, bool) {
	st, ok := ReadState(p)
	if !ok {
		return State{}, false
	}
	if GatewayIsOurs(ctx, st.GatewayPort, s) != nil || RuntimeIsOurs(ctx, st.RuntimePort, p) != nil {
		return State{}, false
	}
	return st, true
}

func WaitReady(ctx context.Context, check func(context.Context) error) error {
	var last error
	for {
		if last = check(ctx); last == nil {
			return nil
		}
		if errors.Is(last, ErrNotOurs) {
			return last
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (last answer: %v)", ctx.Err(), last)
		case <-time.After(250 * time.Millisecond):
		}
	}
}
