package devstack

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPrepare_MakesPrivateKeysOnceAndKeepsThem(t *testing.T) {
	p := PathsAt(filepath.Join(t.TempDir(), "dev"))
	a, err := Prepare(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.AdminKey) != 64 || a.AdminKey == a.MasterKey || a.MasterKey == a.InstanceID {
		t.Fatalf("keys are not distinct 256-bit values: %d", len(a.AdminKey))
	}
	for _, f := range []string{"admin.key", "master.key", "instance.id"} {
		st, err := os.Stat(filepath.Join(p.Secrets, f))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, err, st.Mode())
		}
	}
	for _, d := range []string{p.Root, p.Secrets, p.Runtime, p.Gateway, p.Logs} {
		st, _ := os.Stat(d)
		if st.Mode().Perm() != 0o700 {
			t.Fatalf("%s is %o", d, st.Mode().Perm())
		}
	}
	b, err := Prepare(p)
	if err != nil || b != a {
		t.Fatalf("second start changed the keys: %v", err)
	}
}

func TestPrepare_RefusesKeysOthersCanRead(t *testing.T) {
	p := PathsAt(filepath.Join(t.TempDir(), "dev"))
	if _, err := Prepare(p); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(p.Secrets, "admin.key")
	if err := os.Chmod(key, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(p); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("a readable key was used: %v", err)
	}
	_ = os.Chmod(key, 0o600)
	if err := os.Chmod(p.Secrets, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(p); err == nil || !strings.Contains(err.Error(), "chmod 700") {
		t.Fatalf("a readable folder was used: %v", err)
	}
}

func TestFreePort_NeverTakesAPortInUse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	busy := l.Addr().(*net.TCPAddr).Port
	got, err := FreePort(busy)
	if err != nil {
		t.Fatal(err)
	}
	if got.Port == busy || !got.Moved() || got.Preferred != busy {
		t.Fatalf("%+v", got)
	}
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal("the program on the busy port was disturbed")
	}
	_ = c.Close()
}

func TestRuntimeConfig_ListensOnThisMachineOnly(t *testing.T) {
	p := PathsAt("/home/x/.tide/dev")
	y := string(RuntimeConfigYAML(p, 8000, 8013))
	for _, want := range []string{`host: "127.0.0.1"`, "port: 8000", `public_base_url: "http://127.0.0.1:8000"`, `gateway_url: "http://127.0.0.1:8013"`, "gateway_tokens:\n    enabled: true"} {
		if !strings.Contains(y, want) {
			t.Fatalf("missing %q in\n%s", want, y)
		}
	}
}

func TestChildEnv_DropsInheritedTideSettings(t *testing.T) {
	p := PathsAt("/d")
	s := Secrets{AdminKey: "a", MasterKey: "m", InstanceID: "i"}
	env := strings.Join(GatewayEnv([]string{"PATH=/bin", "TIDE_GATEWAY_ADDR=0.0.0.0:80", "TIDE_GATEWAY_ADMIN_KEY=leaked", "TIDE_GATEWAY_ALLOWED_PRIVATE_HOSTS=10.0.0.0/8"}, p, s, 8000, 8013, []string{DefaultLocalModel}, "sqlite:/d/gateway/gateway.db"), "\n")
	if strings.Contains(env, "0.0.0.0") || strings.Contains(env, "leaked") || strings.Contains(env, "10.0.0.0/8") || !strings.Contains(env, "TIDE_GATEWAY_ALLOWED_PRIVATE_HOSTS=127.0.0.1:11434") || !strings.Contains(env, "TIDE_GATEWAY_ADDR=127.0.0.1:8013") || !strings.Contains(env, "PATH=/bin") {
		t.Fatal(env)
	}
	if !strings.Contains(env, "TIDE_GATEWAY_TRACES_CONTENT=true") {
		t.Fatalf("tide dev keeps the messages of its traces, on this machine: %s", env)
	}
	renv := strings.Join(RuntimeEnv([]string{"TIDE_SERVER__HOST=0.0.0.0", "HOME=/h"}, p), "\n")
	if strings.Contains(renv, "0.0.0.0") || strings.Contains(renv, "TIDE_GATEWAY_ADMIN_KEY") || !strings.Contains(renv, "TIDE_DATA_DIR=/d/runtime") {
		t.Fatal(renv)
	}
}

func listenOn(t *testing.T, h http.Handler) int {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	n, _ := strconv.Atoi(port)
	return n
}

func TestGatewayIsOurs_RefusesAnImpostor(t *testing.T) {
	s := Secrets{InstanceID: "ours"}
	ours := listenOn(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","instance":"ours"}`))
	}))
	other := listenOn(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	if err := GatewayIsOurs(context.Background(), ours, s); err != nil {
		t.Fatal(err)
	}
	if err := GatewayIsOurs(context.Background(), other, s); !errors.Is(err, ErrNotOurs) {
		t.Fatalf("impostor accepted: %v", err)
	}
}

func TestRuntimeIsOurs_ChecksTheSigningKey(t *testing.T) {
	p := PathsAt(t.TempDir())
	_ = os.MkdirAll(p.Runtime, 0o700)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	_ = os.WriteFile(p.SigningKey(), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
	jwks := func(k *ecdsa.PrivateKey) http.Handler {
		pt, _ := k.PublicKey.Bytes()
		enc := base64.RawURLEncoding
		body, _ := json.Marshal(map[string]any{"keys": []map[string]string{{"kty": "EC", "crv": "P-256", "x": enc.EncodeToString(pt[1:33]), "y": enc.EncodeToString(pt[33:])}}})
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err := RuntimeIsOurs(context.Background(), listenOn(t, jwks(key)), p); err != nil {
		t.Fatal(err)
	}
	if err := RuntimeIsOurs(context.Background(), listenOn(t, jwks(other)), p); !errors.Is(err, ErrNotOurs) {
		t.Fatalf("a runtime with another key was taken for ours: %v", err)
	}
}

func TestSignInLink_PutsTheCodeAfterTheHash(t *testing.T) {
	s := Secrets{AdminKey: strings.Repeat("a", 64)}
	var auth string
	port := listenOn(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.Method != http.MethodPost || r.URL.Path != "/admin/local-sign-in/codes" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"code":"c0de","expires_in":120}`))
	}))
	link, err := SignInLink(context.Background(), port, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(link, "/dashboard/#code=c0de") || strings.Contains(link, s.AdminKey) || auth != "Bearer "+s.AdminKey {
		t.Fatalf("%s / %s", link, auth)
	}
}

func TestRunning_ForgetsAStackThatIsNotOursAnymore(t *testing.T) {
	p := PathsAt(t.TempDir())
	_ = os.MkdirAll(p.Root, 0o700)
	s := Secrets{InstanceID: "ours"}
	other := listenOn(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","instance":"someone-else"}`))
	}))
	_ = WriteState(p, State{RuntimePort: other, GatewayPort: other})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, ok := Running(ctx, p, s); ok {
		t.Fatal("tide dev would reuse a stack that is not its own")
	}
}

func TestLocalModels_OpensAPortNeverAWholeAddress(t *testing.T) {
	got, err := LocalModels([]string{" 127.0.0.1:11434 ", "", "[::1]:8080"})
	if err != nil || len(got) != 2 || got[0] != "127.0.0.1:11434" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"127.0.0.1", "10.0.0.0/8", "localhost", ":11434", "127.0.0.1:0", "127.0.0.1:x"} {
		if _, err := LocalModels([]string{bad}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestDefaultLocalModels_NeverOpensTheRuntimeOrTheGateway(t *testing.T) {
	open, skipped := DefaultLocalModels(36525, 46309, RuntimePort, GatewayPort)
	joined := "," + strings.Join(open, ",") + ","
	for _, want := range []string{",127.0.0.1:11434,", ",localhost:11434,", ",[::1]:11434,", ",localhost:1234,", ",127.0.0.1:8080,"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
	if strings.Contains(joined, ":8000,") || strings.Contains(joined, ":8002,") {
		t.Fatalf("its own ports were opened: %s", joined)
	}
	if len(skipped) != 1 || skipped[0].Server.Name != "vLLM" {
		t.Fatalf("%+v", skipped)
	}
	keep, dropped := WithoutOwnPorts([]string{"127.0.0.1:9000", "localhost:8002"}, 8000, 8002)
	if len(keep) != 1 || keep[0] != "127.0.0.1:9000" || len(dropped) != 1 {
		t.Fatalf("%v %v", keep, dropped)
	}
}

func TestGatewayDatabase_SQLiteUntilSetupSavesAPrivatePostgresAddress(t *testing.T) {
	p := PathsAt(filepath.Join(t.TempDir(), "dev"))
	if _, err := Prepare(p); err != nil {
		t.Fatal(err)
	}
	dsn, err := GatewayDatabase(p)
	if err != nil || !strings.HasPrefix(dsn, "sqlite:") || DescribeDatabase(dsn) != "SQLite" {
		t.Fatalf("%q %v", dsn, err)
	}
	_ = os.WriteFile(p.DatabaseFile(), []byte("postgres://tide:pw@db.example:5432/tide\n"), 0o600)
	dsn, err = GatewayDatabase(p)
	if err != nil || dsn != "postgres://tide:pw@db.example:5432/tide" {
		t.Fatalf("%q %v", dsn, err)
	}
	if d := DescribeDatabase(dsn); d != "Postgres on db.example:5432/tide" {
		t.Fatal(d)
	}
	_ = os.Chmod(p.DatabaseFile(), 0o644)
	if _, err := GatewayDatabase(p); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("an address others can read was used: %v", err)
	}
	_ = os.WriteFile(p.DatabaseFile(), []byte("mysql://x"), 0o600)
	_ = os.Chmod(p.DatabaseFile(), 0o600)
	if _, err := GatewayDatabase(p); err == nil {
		t.Fatal("a file without a Postgres address was used")
	}
	env := strings.Join(GatewayEnv(nil, p, Secrets{}, 8000, 8002, nil, "sqlite:/x"), "\n")
	if !strings.Contains(env, "TIDE_GATEWAY_SETUP_DATABASE_FILE="+p.DatabaseFile()) || !strings.Contains(env, "TIDE_GATEWAY_DATABASE_URL=sqlite:/x") {
		t.Fatal(env)
	}
}
