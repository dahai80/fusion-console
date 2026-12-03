package server

// Pipeline access: the Pipeline page is invite-only. An invite is an
// Ed25519-signed token minted offline by the maintainer (cmd/pipeline-invite)
// and verified here against the embedded public key — no network, no
// account server, nothing to keep running. The redeemed token is stored in
// config.json (factory_ai.invite) and re-verified on every check, so an
// expired invite locks the page again without any extra state.
//
// Token format: "fpi1." + b64url(payload JSON) + "." + b64url(signature),
// where the signature covers the "fpi1.<payload>" prefix.

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const pipelineInvitePrefix = "fpi1."

// pipelineInvitePubKeys are the accepted invite-signing public keys
// (base64 std). Rotating the signing key appends the new key here; dropping
// an old key revokes every invite it signed. Tests swap this slice.
var pipelineInvitePubKeys = []string{
	"TQUJOBT/kacV6rzP6afEgMTW1K27NjRMAGDRsNEZHs4=",
}

type pipelineInvite struct {
	Sub string `json:"sub"`           // who the invite was issued to
	Iat int64  `json:"iat"`           // issued at (unix)
	Exp int64  `json:"exp,omitempty"` // expiry (unix); 0 = no expiry
	Jti string `json:"jti"`           // random id, for the maintainer's own records
}

// extractInviteToken accepts the bare token, an invite link carrying it in
// the "invite" query/fragment parameter, or text with the token embedded.
func extractInviteToken(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.Index(raw, pipelineInvitePrefix); i >= 0 {
		tok := raw[i:]
		if j := strings.IndexAny(tok, " \t\r\n&#\"'"); j >= 0 {
			tok = tok[:j]
		}
		if u, err := url.QueryUnescape(tok); err == nil {
			tok = u
		}
		return tok
	}
	return raw
}

var (
	errInviteMalformed = errors.New("邀请码格式不对，请复制完整的邀请链接或邀请码")
	errInviteSignature = errors.New("邀请码无效：签名校验没通过")
	errInviteExpired   = errors.New("邀请码已过期，请联系发放人重新获取")
)

// verifyPipelineInvite checks the signature against every accepted key and
// the expiry against now.
func verifyPipelineInvite(token string, now time.Time) (pipelineInvite, error) {
	var inv pipelineInvite
	if !strings.HasPrefix(token, pipelineInvitePrefix) {
		return inv, errInviteMalformed
	}
	rest := strings.TrimPrefix(token, pipelineInvitePrefix)
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 || dot == len(rest)-1 {
		return inv, errInviteMalformed
	}
	payloadB64, sigB64 := rest[:dot], rest[dot+1:]
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return inv, errInviteMalformed
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return inv, errInviteMalformed
	}
	signed := []byte(pipelineInvitePrefix + payloadB64)
	ok := false
	for _, k := range pipelineInvitePubKeys {
		pub, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			continue
		}
		if ed25519.Verify(ed25519.PublicKey(pub), signed, sig) {
			ok = true
			break
		}
	}
	if !ok {
		return inv, errInviteSignature
	}
	if err := json.Unmarshal(payload, &inv); err != nil || strings.TrimSpace(inv.Sub) == "" {
		return inv, errInviteMalformed
	}
	if inv.Exp > 0 && now.Unix() > inv.Exp {
		return inv, errInviteExpired
	}
	return inv, nil
}

type pipelineAccessOut struct {
	Allowed bool   `json:"allowed"`
	Holder  string `json:"holder,omitempty"`
	Expires int64  `json:"expires,omitempty"`
	Reason  string `json:"reason,omitempty"` // human-readable lock reason
}

func (s *Server) pipelineAccess() pipelineAccessOut {
	tok := ""
	if s.cfg != nil {
		tok = strings.TrimSpace(s.cfg.FactoryAI.Invite)
	}
	if tok == "" {
		return pipelineAccessOut{Reason: "Pipeline 目前邀请制开放"}
	}
	inv, err := verifyPipelineInvite(tok, time.Now())
	if err != nil {
		return pipelineAccessOut{Reason: err.Error()}
	}
	return pipelineAccessOut{Allowed: true, Holder: inv.Sub, Expires: inv.Exp}
}

func (s *Server) pipelineAllowed() bool { return s.pipelineAccess().Allowed }

// requirePipeline guards every /api/pipeline/* route except the access
// routes themselves. Locked consoles get a 403 the frontend recognizes.
func (s *Server) requirePipeline(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if acc := s.pipelineAccess(); !acc.Allowed {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": acc.Reason, "code": "pipeline_locked"})
			return
		}
		h(w, r)
	}
}

func (s *Server) handlePipelineAccessGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pipelineAccess())
}

// handlePipelineAccessRedeem verifies and stores an invite. Accepts the bare
// token or a whole invite link.
func (s *Server) handlePipelineAccessRedeem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Invite string `json:"invite"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	tok := extractInviteToken(req.Invite)
	inv, err := verifyPipelineInvite(tok, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.pipeSetup.cfgMu.Lock()
	s.cfg.FactoryAI.Invite = tok
	err = s.cfg.Save(s.cfgDir)
	s.pipeSetup.cfgMu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("save config: %v", err)})
		return
	}
	log.Printf("server: pipeline invite redeemed (holder=%s jti=%s)", inv.Sub, inv.Jti)
	writeJSON(w, http.StatusOK, s.pipelineAccess())
}
