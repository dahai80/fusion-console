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
	"io"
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
	"github.com/dahai80/fusion-console/internal/pipelineinvite"
)

type testV1Payload struct {
	Sub string `json:"sub"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp,omitempty"`
	Jti string `json:"jti"`
}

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
	payload, _ := json.Marshal(testV1Payload{Sub: sub, Iat: time.Now().Unix(), Exp: exp, Jti: "t1"})
	p64 := base64.RawURLEncoding.EncodeToString(payload)
	sig := ed25519.Sign(priv, []byte(pipelineinvite.PrefixV1+p64))
	return pipelineinvite.PrefixV1 + p64 + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestVerifyPipelineInvite(t *testing.T) {
	mint := withTestInviteKey(t)
	now := time.Now()
	good := mint("alice", now.Add(time.Hour).Unix())
	if inv, err := verifyPipelineInvite(good, now); err != nil || inv.Holder != "alice" {
		t.Fatalf("good invite: %v %+v", err, inv)
	}
	if _, err := verifyPipelineInvite(mint("bob", 0), now); err != nil {
		t.Fatalf("no-expiry invite: %v", err)
	}
	if _, err := verifyPipelineInvite(mint("carol", now.Add(-time.Minute).Unix()), now); err != errInviteExpired {
		t.Fatalf("expired: got %v", err)
	}
	// Tampered payload (signature no longer matches).
	parts := strings.Split(strings.TrimPrefix(good, pipelineinvite.PrefixV1), ".")
	forged, _ := json.Marshal(testV1Payload{Sub: "mallory", Iat: now.Unix()})
	tampered := pipelineinvite.PrefixV1 + base64.RawURLEncoding.EncodeToString(forged) + "." + parts[1]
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
	if err != nil || !strings.HasPrefix(loaded.DomainFactory.Invite, pipelineinvite.PrefixV1) {
		t.Fatalf("invite not persisted: %v %q", err, loaded.DomainFactory.Invite)
	}
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != 200 {
		t.Fatalf("unlocked: %d", rec.Code)
	}

	// An expired stored invite locks again with a human reason.
	s.cfg.DomainFactory.Invite = mint("alice", time.Now().Add(-time.Hour).Unix())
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
		if strings.HasSuffix(name, "/domain-factory") {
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
	top := "domain-factory-v0.1.2-darwin-arm64"
	blob := makeEngineTarGz(t, map[string]string{
		top + "/domain-factory":                         "#!/bin/sh\necho 0.1.2\n",
		top + "/sidecar/channel-bridge/main.py":     "print('x')\n",
		top + "/sidecar/channel-bridge/keychain.py": "",
	})
	dest := filepath.Join(t.TempDir(), "eng")
	if err := extractEngine(blob, top, dest); err != nil {
		t.Fatal(err)
	}
	if !isExecutable(filepath.Join(dest, "bin", "domain-factory")) {
		t.Fatal("binary not placed under bin/")
	}
	if _, err := os.Stat(filepath.Join(dest, "sidecar", "channel-bridge", "main.py")); err != nil {
		t.Fatal("sidecar not extracted")
	}
	evil := makeEngineTarGz(t, map[string]string{top + "/domain-factory": "x", top + "/../../escape": "x"})
	if err := extractEngine(evil, top, filepath.Join(t.TempDir(), "eng2")); err == nil {
		t.Fatal("path traversal accepted")
	}
}

func TestDownloadDomainFactoryChecksum(t *testing.T) {
	if os.Getenv("GOOS") == "windows" {
		t.Skip()
	}
	name := fmt.Sprintf("domain-factory-%s-%s-%s", domainFactoryPinnedVersion, runtime.GOOS, runtime.GOARCH)
	wantVer := strings.TrimPrefix(domainFactoryPinnedVersion, "v")
	blob := makeEngineTarGz(t, map[string]string{name + "/domain-factory": "#!/bin/sh\necho " + wantVer + "\n"})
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
	old := domainFactoryReleaseBase
	domainFactoryReleaseBase = srv.URL
	defer func() { domainFactoryReleaseBase = old }()

	s := &Server{cfg: &config.Config{}, cfgDir: t.TempDir()}
	st := &pipelineSetupState{}
	served = strings.Repeat("0", 64)
	if _, err := s.downloadDomainFactory(t.Context(), st); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad checksum accepted: %v", err)
	}
	served = goodSum
	bin, err := s.downloadDomainFactory(t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	if got, v := s.resolveDomainFactoryBinary(); got != bin || v != wantVer {
		t.Fatalf("resolve after install = %q %q, want %q %q", got, v, bin, wantVer)
	}
}

func TestInstallHTTPClientBypassesLoopbackForSystemProxy(t *testing.T) {
	proxyHit := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHit = true
		http.Error(w, "proxy used", http.StatusBadGateway)
	}))
	defer proxy.Close()
	// systemProxyURL returns "" while any proxy env var is set, so clear them
	// to exercise the macOS system-proxy path.
	oldFn := systemProxyFn
	systemProxyFn = func() string { return proxy.URL }
	t.Cleanup(func() { systemProxyFn = oldFn })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("local"))
	}))
	defer srv.Close()
	resp, err := installHTTPClient().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if proxyHit || string(body) != "local" {
		t.Fatalf("loopback request went through the system proxy: proxy_hit=%v body=%q", proxyHit, body)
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
	t.Setenv("FUSION_DOMAIN_FACTORY_CONFIG_ROOT", root)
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

// withTestTierKeys installs fresh root + derived member keys and returns the
// root private key and member seed.
func withTestTierKeys(t *testing.T) (ed25519.PrivateKey, []byte) {
	t.Helper()
	rootPub, root, _ := ed25519.GenerateKey(rand.Reader)
	memberSeed := pipelineinvite.DeriveMemberSeed(root.Seed())
	memberPub := ed25519.NewKeyFromSeed(memberSeed).Public().(ed25519.PublicKey)
	oldR, oldM := pipelineInvitePubKeys, pipelineMemberPubKeys
	pipelineInvitePubKeys = []string{base64.StdEncoding.EncodeToString(rootPub)}
	pipelineMemberPubKeys = []string{base64.StdEncoding.EncodeToString(memberPub)}
	t.Cleanup(func() { pipelineInvitePubKeys, pipelineMemberPubKeys = oldR, oldM })
	return root, memberSeed
}

func TestInviteTiers(t *testing.T) {
	root, memberSeed := withTestTierKeys(t)
	now := time.Now()
	admin, err := pipelineinvite.Mint(root, pipelineinvite.RoleAdmin, 0, memberSeed)
	if err != nil {
		t.Fatal(err)
	}
	c, err := verifyPipelineInvite(admin, now)
	if err != nil || c.Role != pipelineinvite.RoleAdmin || !bytes.Equal(c.MemberSeed, memberSeed) {
		t.Fatalf("admin: %v %+v", err, c)
	}
	member, _ := pipelineinvite.Mint(ed25519.NewKeyFromSeed(memberSeed), pipelineinvite.RoleMember, now.Add(time.Hour).Unix(), nil)
	if c, err := verifyPipelineInvite(member, now); err != nil || c.Role != pipelineinvite.RoleMember || c.MemberSeed != nil {
		t.Fatalf("member: %v %+v", err, c)
	}
	// The member key cannot sign an admin code.
	forged, _ := pipelineinvite.Mint(ed25519.NewKeyFromSeed(memberSeed), pipelineinvite.RoleAdmin, 0, memberSeed)
	if _, err := verifyPipelineInvite(forged, now); err != errInviteSignature {
		t.Fatalf("member-signed admin code: %v", err)
	}
	// Display safety: no dashboard-masked shapes, and the board's elided
	// form is reported as truncated.
	for _, code := range []string{admin, member} {
		if strings.Contains(code, "eyJ") || strings.Contains(code, "sk-") {
			t.Fatalf("mask-like code %s", code)
		}
		if _, err := verifyPipelineInvite(code[:12]+"…"+code[len(code)-20:], now); err != errInviteTruncated {
			t.Fatalf("elided: %v", err)
		}
		wrapped := "邀请码：\n" + code[:40] + "\n" + code[40:] + "\n请查收"
		if got := extractInviteToken(wrapped); got != code {
			t.Fatalf("wrapped extract: %q", got)
		}
		if got := extractInviteToken("http://127.0.0.1:11480/?pipeline_invite=" + code); got != code {
			t.Fatalf("link extract: %q", got)
		}
	}
}

func TestInviteAdminBoundary(t *testing.T) {
	root, memberSeed := withTestTierKeys(t)
	s := newPipelineTestServer(t, filepath.Join(t.TempDir(), "down.sock"))
	s.cfgDir = t.TempDir()
	m := http.NewServeMux()
	m.HandleFunc("GET /api/pipeline/invites", s.requirePipelineAdmin(s.handlePipelineInvitesList))
	m.HandleFunc("POST /api/pipeline/invites", s.requirePipelineAdmin(s.handlePipelineInviteCreate))
	m.HandleFunc("DELETE /api/pipeline/invites/{id}", s.requirePipelineAdmin(s.handlePipelineInviteDelete))
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	redeem := func(code string) {
		body, _ := json.Marshal(map[string]string{"invite": code})
		rec := httptest.NewRecorder()
		s.handlePipelineAccessRedeem(rec, httptest.NewRequest("POST", "/api/pipeline/access", bytes.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("redeem: %d %s", rec.Code, rec.Body.String())
		}
	}

	// Locked: no management.
	if rec := do("GET", "/api/pipeline/invites", ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), "pipeline_locked") {
		t.Fatalf("locked list: %d %s", rec.Code, rec.Body.String())
	}
	// Member console: unlocked but no management, no minting.
	member, _ := pipelineinvite.Mint(ed25519.NewKeyFromSeed(memberSeed), pipelineinvite.RoleMember, 0, nil)
	redeem(member)
	if acc := s.pipelineAccess(); !acc.Allowed || acc.Role != "member" {
		t.Fatalf("member access: %+v", acc)
	}
	for _, rq := range [][3]string{{"GET", "/api/pipeline/invites", ""}, {"POST", "/api/pipeline/invites", `{"name":"x"}`}, {"DELETE", "/api/pipeline/invites/abc", ""}} {
		if rec := do(rq[0], rq[1], rq[2]); rec.Code != 403 || !strings.Contains(rec.Body.String(), "pipeline_admin_only") {
			t.Fatalf("member %s %s: %d %s", rq[0], rq[1], rec.Code, rec.Body.String())
		}
	}
	// Legacy v1 code: member tier.
	redeem(mintTestInvite(root, "老链接", 0))
	if acc := s.pipelineAccess(); !acc.Allowed || acc.Role != "member" || acc.Holder != "老链接" {
		t.Fatalf("v1 access: %+v", acc)
	}
	// Admin console: mint, list, delete.
	admin, _ := pipelineinvite.Mint(root, pipelineinvite.RoleAdmin, 0, memberSeed)
	redeem(admin)
	if acc := s.pipelineAccess(); acc.Role != "admin" {
		t.Fatalf("admin access: %+v", acc)
	}
	rec := do("POST", "/api/pipeline/invites", `{"name":"张三","days":30}`)
	if rec.Code != 200 {
		t.Fatalf("mint: %d %s", rec.Code, rec.Body.String())
	}
	var item config.IssuedInvite
	_ = json.Unmarshal(rec.Body.Bytes(), &item)
	if c, err := verifyPipelineInvite(item.Code, time.Now()); err != nil || c.Role != "member" || item.Name != "张三" || item.Expires == 0 {
		t.Fatalf("minted code: %v %+v %+v", err, c, item)
	}
	if rec := do("POST", "/api/pipeline/invites", `{"days":-1}`); rec.Code != 400 {
		t.Fatalf("bad days: %d", rec.Code)
	}
	rec = do("GET", "/api/pipeline/invites", "")
	var list pipelineInvitesOut
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != 200 || list.Self != admin || len(list.Items) != 1 || list.Items[0].ID != item.ID {
		t.Fatalf("list: %d %+v", rec.Code, list)
	}
	loaded, _ := config.Load(s.cfgDir)
	if len(loaded.DomainFactory.Issued) != 1 {
		t.Fatalf("issued not persisted: %+v", loaded.DomainFactory.Issued)
	}
	if rec := do("DELETE", "/api/pipeline/invites/"+item.ID, ""); rec.Code != 200 || len(s.cfg.DomainFactory.Issued) != 0 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("DELETE", "/api/pipeline/invites/"+item.ID, ""); rec.Code != 404 {
		t.Fatalf("delete again: %d", rec.Code)
	}
	// A member code does not replace the admin code by accident...
	redeem(item.Code)
	if acc := s.pipelineAccess(); acc.Role != "admin" || s.cfg.DomainFactory.Invite != admin {
		t.Fatalf("member code downgraded admin console: %+v", acc)
	}
	// ...only when forced.
	body, _ := json.Marshal(map[string]any{"invite": item.Code, "force": true})
	rec = httptest.NewRecorder()
	s.handlePipelineAccessRedeem(rec, httptest.NewRequest("POST", "/api/pipeline/access", bytes.NewReader(body)))
	if rec.Code != 200 || s.pipelineAccess().Role != "member" {
		t.Fatalf("forced redeem: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/api/pipeline/invites", ""); rec.Code != 403 {
		t.Fatalf("downgraded console still manages: %d", rec.Code)
	}
}
