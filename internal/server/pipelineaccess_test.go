package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

// withTestInviteKey swaps the accepted public keys for a fresh test key and
// returns a minting func.
func withTestInviteKey(t *testing.T) func(sub string, exp int64) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := pipelineInvitePubKeys
	pipelineInvitePubKeys = []string{base64.StdEncoding.EncodeToString(pub)}
	t.Cleanup(func() { pipelineInvitePubKeys = old })
	return func(sub string, exp int64) string { return mintTestInvite(priv, sub, exp) }
}

func mintTestInvite(priv ed25519.PrivateKey, sub string, exp int64) string {
	payload, _ := json.Marshal(pipelineInvite{Sub: sub, Iat: time.Now().Unix(), Exp: exp, Jti: "t1"})
	p64 := base64.RawURLEncoding.EncodeToString(payload)
	sig := ed25519.Sign(priv, []byte(pipelineInvitePrefix+p64))
	return pipelineInvitePrefix + p64 + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestVerifyPipelineInvite(t *testing.T) {
	mint := withTestInviteKey(t)
	now := time.Now()
	good := mint("alice", now.Add(time.Hour).Unix())
	if inv, err := verifyPipelineInvite(good, now); err != nil || inv.Sub != "alice" {
		t.Fatalf("good invite: %v %+v", err, inv)
	}
	if _, err := verifyPipelineInvite(mint("bob", 0), now); err != nil {
		t.Fatalf("no-expiry invite: %v", err)
	}
	if _, err := verifyPipelineInvite(mint("carol", now.Add(-time.Minute).Unix()), now); err != errInviteExpired {
		t.Fatalf("expired: got %v", err)
	}
	// Tampered payload (signature no longer matches).
	parts := strings.Split(strings.TrimPrefix(good, pipelineInvitePrefix), ".")
	forged, _ := json.Marshal(pipelineInvite{Sub: "mallory", Iat: now.Unix()})
	tampered := pipelineInvitePrefix + base64.RawURLEncoding.EncodeToString(forged) + "." + parts[1]
	if _, err := verifyPipelineInvite(tampered, now); err != errInviteSignature {
		t.Fatalf("tampered: got %v", err)
	}
	// Signed by a key the console does not trust.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := verifyPipelineInvite(mintTestInvite(other, "eve", 0), now); err != errInviteSignature {
		t.Fatalf("foreign key: got %v", err)
	}
	for _, bad := range []string{"", "hello", "fpi1.", "fpi1.abc", "fpi1.abc.def"} {
		if _, err := verifyPipelineInvite(bad, now); err == nil {
			t.Fatalf("%q verified", bad)
		}
	}
}

func TestExtractInviteToken(t *testing.T) {
	mint := withTestInviteKey(t)
	tok := mint("alice", 0)
	for _, in := range []string{
		tok,
		"  " + tok + "\n",
		"http://127.0.0.1:11480/?pipeline_invite=" + url.QueryEscape(tok),
		"https://host.ts.net:11480/?pipeline_invite=" + tok + "&x=1",
		"邀请码：" + tok + " 有效期一年",
	} {
		if got := extractInviteToken(in); got != tok {
			t.Fatalf("extract(%q) = %q", in, got)
		}
	}
}

func TestPipelineRoutesLockedWithoutInvite(t *testing.T) {
	mint := withTestInviteKey(t)
	s := newPipelineTestServer(t, filepath.Join(t.TempDir(), "down.sock"))
	s.cfgDir = t.TempDir()
	h := s.requirePipeline(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })

	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "pipeline_locked") {
		t.Fatalf("locked: %d %s", rec.Code, rec.Body.String())
	}

	// Redeem a bad code: 400, still locked.
	rec = httptest.NewRecorder()
	s.handlePipelineAccessRedeem(rec, httptest.NewRequest("POST", "/api/pipeline/access", strings.NewReader(`{"invite":"fpi1.nope.nope"}`)))
	if rec.Code != http.StatusBadRequest || s.pipelineAllowed() {
		t.Fatalf("bad redeem: %d allowed=%v", rec.Code, s.pipelineAllowed())
	}

	// Redeem a link: stored, persisted, unlocked.
	body, _ := json.Marshal(map[string]string{"invite": "http://127.0.0.1:11480/?pipeline_invite=" + url.QueryEscape(mint("alice", 0))})
	rec = httptest.NewRecorder()
	s.handlePipelineAccessRedeem(rec, httptest.NewRequest("POST", "/api/pipeline/access", bytes.NewReader(body)))
	if rec.Code != http.StatusOK || !s.pipelineAllowed() {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body.String())
	}
	loaded, err := config.Load(s.cfgDir)
	if err != nil || !strings.HasPrefix(loaded.FactoryAI.Invite, pipelineInvitePrefix) {
		t.Fatalf("invite not persisted: %v %q", err, loaded.FactoryAI.Invite)
	}
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != 200 {
		t.Fatalf("unlocked: %d", rec.Code)
	}

	// An expired stored invite locks again with a human reason.
	s.cfg.FactoryAI.Invite = mint("alice", time.Now().Add(-time.Hour).Unix())
	if acc := s.pipelineAccess(); acc.Allowed || !strings.Contains(acc.Reason, "过期") {
		t.Fatalf("expired stored invite: %+v", acc)
	}
}

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		have, want string
		ok         bool
	}{
		{"0.1.2", "v0.1.2", true}, {"0.1.10", "v0.1.2", true}, {"0.1.1", "v0.1.2", false},
		{"0.2.0", "v0.1.2", true}, {"v1.0.0", "v0.1.2", true}, {"0.1.2-dirty", "v0.1.2", true}, {"", "v0.1.2", false},
	}
	for _, c := range cases {
		if got := versionAtLeast(c.have, c.want); got != c.ok {
			t.Fatalf("versionAtLeast(%q,%q)=%v", c.have, c.want, got)
		}
	}
}

func makeEngineTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		mode := int64(0o644)
		if strings.HasSuffix(name, "/factory-ai") {
			mode = 0o755
		}
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestExtractEngineLayoutAndTraversal(t *testing.T) {
	top := "factory-ai-v0.1.2-darwin-arm64"
	blob := makeEngineTarGz(t, map[string]string{
		top + "/factory-ai":                         "#!/bin/sh\necho 0.1.2\n",
		top + "/sidecar/channel-bridge/main.py":     "print('x')\n",
		top + "/sidecar/channel-bridge/keychain.py": "",
	})
	dest := filepath.Join(t.TempDir(), "eng")
	if err := extractEngine(blob, top, dest); err != nil {
		t.Fatal(err)
	}
	if !isExecutable(filepath.Join(dest, "bin", "factory-ai")) {
		t.Fatal("binary not placed under bin/")
	}
	if _, err := os.Stat(filepath.Join(dest, "sidecar", "channel-bridge", "main.py")); err != nil {
		t.Fatal("sidecar not extracted")
	}
	evil := makeEngineTarGz(t, map[string]string{top + "/factory-ai": "x", top + "/../../escape": "x"})
	if err := extractEngine(evil, top, filepath.Join(t.TempDir(), "eng2")); err == nil {
		t.Fatal("path traversal accepted")
	}
}

func TestDownloadFactoryAIChecksum(t *testing.T) {
	if os.Getenv("GOOS") == "windows" {
		t.Skip()
	}
	name := fmt.Sprintf("factory-ai-%s-%s-%s", factoryAIPinnedVersion, runtime.GOOS, runtime.GOARCH)
	blob := makeEngineTarGz(t, map[string]string{name + "/factory-ai": "#!/bin/sh\necho 0.1.2\n"})
	sum := sha256.Sum256(blob)
	goodSum := hex.EncodeToString(sum[:])
	var served string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ".sha256"):
			fmt.Fprintf(w, "%s  %s.tar.gz\n", served, name)
		case strings.HasSuffix(r.URL.Path, ".tar.gz"):
			_, _ = w.Write(blob)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := factoryAIReleaseBase
	factoryAIReleaseBase = srv.URL
	defer func() { factoryAIReleaseBase = old }()

	s := &Server{cfg: &config.Config{}, cfgDir: t.TempDir()}
	st := &pipelineSetupState{}
	served = strings.Repeat("0", 64)
	if _, err := s.downloadFactoryAI(t.Context(), st); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad checksum accepted: %v", err)
	}
	served = goodSum
	bin, err := s.downloadFactoryAI(t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	if got, v := s.resolveFactoryAIBinary(); got != bin || v != "0.1.2" {
		t.Fatalf("resolve after install = %q %q, want %q", got, v, bin)
	}
}

func TestDeriveLeadTitle(t *testing.T) {
	cases := map[string]string{
		"": "未命名需求",
		"\n\n# 会员小程序。需要积分和优惠券\n预算 3 万":   "会员小程序",
		"做一个销售数据看板，按区域汇总每日订单，接入现有 MySQL": "做一个销售数据看板，按区域汇总每日订单，接入现有 MySQL",
		strings.Repeat("长", 60):                 strings.Repeat("长", 30) + "…",
		"Build a landing page. Deadline Friday": "Build a landing page",
	}
	for in, want := range cases {
		if got := deriveLeadTitle(in); got != want {
			t.Fatalf("deriveLeadTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseScutilProxy(t *testing.T) {
	out := "<dictionary> {\n  HTTPEnable : 1\n  HTTPPort : 7890\n  HTTPProxy : 127.0.0.1\n  HTTPSEnable : 1\n  HTTPSPort : 7891\n  HTTPSProxy : 127.0.0.1\n}\n"
	if got := parseScutilProxy(out); got != "http://127.0.0.1:7891" {
		t.Fatalf("got %q", got)
	}
	if got := parseScutilProxy("<dictionary> {\n  HTTPSEnable : 0\n}\n"); got != "" {
		t.Fatalf("disabled proxy parsed as %q", got)
	}
}

func TestStageReviewArtifactPath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FUSION_FACTORY_AI_CONFIG_ROOT", root)
	docs := filepath.Join(root, "ai-0001", "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "requirements-brief.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := bpStage{ID: "S0", Reviews: []string{"requirements-brief"}}
	got, ok := stageReviewArtifactPath("ai-0001", st)
	if !ok || got != filepath.Join(docs, "requirements-brief.md") {
		t.Fatalf("review artifact: got %q ok=%v", got, ok)
	}
	if _, ok := stageReviewArtifactPath("ai-0001", bpStage{Reviews: []string{"../secret"}}); ok {
		t.Fatal("path-escaping name must not resolve")
	}
	if _, ok := stageReviewArtifactPath("ai-0001", bpStage{Reviews: []string{"missing"}, Outputs: []string{"requirements-brief.md"}}); !ok {
		t.Fatal("outputs fallback should resolve")
	}
	if _, ok := stageReviewArtifactPath("", st); ok {
		t.Fatal("empty code must not resolve")
	}
}

func TestStudioModelEnvPicksLoopbackGateway(t *testing.T) {
	t.Setenv("FUSION_GATEWAY_API_KEY", "")
	t.Setenv("FUSION_CONSOLE_APIKEY_LOCALGW", "k-local")
	t.Setenv("FUSION_CONSOLE_APIKEY_CLOUD", "k-cloud")
	s := &Server{cfg: &config.Config{Provider: []config.Provider{
		{ID: "cloud", BaseURL: "https://api.example.com/v1", APIKeyID: "cloud", Enabled: true},
		{ID: "off", BaseURL: "http://127.0.0.1:1/v1", APIKeyID: "localgw", Enabled: false},
		{ID: "gw", BaseURL: "http://127.0.0.1:11432", APIKeyID: "localgw", Enabled: true},
	}}}
	env, err := s.studioModelEnv()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"FUSION_GATEWAY_URL=http://127.0.0.1:11432/v1": true, "FUSION_GATEWAY_API_KEY=k-local": true}
	for _, e := range env {
		delete(want, e)
	}
	if len(want) != 0 {
		t.Fatalf("missing env %v in %v", want, env)
	}
	s.cfg.Provider = s.cfg.Provider[:1]
	if _, err := s.studioModelEnv(); !errors.Is(err, errNoLocalGateway) {
		t.Fatalf("cloud-only providers: want errNoLocalGateway, got %v", err)
	}
}
