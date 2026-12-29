package server

// Pipeline access: the Pipeline page is invite-only. Invites are
// Ed25519-signed codes verified offline against the embedded public keys
// (internal/pipelineinvite) — no network, no account server. The redeemed
// code is stored in config.json (domain_factory.invite) and re-verified on every
// check, so an expired code locks the page again without extra state.
//
// Two tiers: an admin code (root-signed) unlocks Pipeline and lets this
// console mint, list and remove member codes from the 邀请 tab; a member code
// unlocks Pipeline only. v1 codes ("fpi1.…") stay valid as member codes.

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/pipelineinvite"
)

// pipelineInvitePubKeys are the accepted root public keys (base64 std):
// they sign admin codes (and v1 / member codes). Rotating appends here;
// dropping a key revokes everything it signed. Tests swap this slice.
var pipelineInvitePubKeys = []string{
	"TQUJOBT/kacV6rzP6afEgMTW1K27NjRMAGDRsNEZHs4=",
}

// pipelineMemberPubKeys are the accepted member-signing public keys. The
// member key is derived from the root seed (pipelineinvite.DeriveMemberSeed)
// and its seed rides inside admin codes, so admin consoles mint member codes
// without the root key. Tests swap this slice.
var pipelineMemberPubKeys = []string{
	"Z2m1uiLU1Cp+rJNk6kWDnVu9JeKJpE0lbS5DT+3KJVk=",
}

func decodePubKeys(in []string) []ed25519.PublicKey {
	out := make([]ed25519.PublicKey, 0, len(in))
	for _, k := range in {
		if b, err := base64.StdEncoding.DecodeString(k); err == nil && len(b) == ed25519.PublicKeySize {
			out = append(out, ed25519.PublicKey(b))
		}
	}
	return out
}

// extractInviteToken accepts the bare code, an invite link, or text with the
// code inside.
func extractInviteToken(raw string) string { return pipelineinvite.Extract(raw) }

var (
	errInviteMalformed = errors.New("邀请码格式不对，请复制完整的邀请链接或邀请码")
	errInviteTruncated = errors.New("邀请码不完整（中间被省略了），请复制完整的邀请码")
	errInviteSignature = errors.New("邀请码无效：签名校验没通过")
	errInviteExpired   = errors.New("邀请码已过期，请联系发放人重新获取")
)

// verifyPipelineInvite checks signature, tier and expiry, mapping failures
// to the Chinese messages the page shows.
func verifyPipelineInvite(token string, now time.Time) (pipelineinvite.Claims, error) {
	c, err := pipelineinvite.Verify(token, decodePubKeys(pipelineInvitePubKeys), decodePubKeys(pipelineMemberPubKeys), now)
	switch {
	case err == nil:
		return c, nil
	case errors.Is(err, pipelineinvite.ErrTruncated):
		return c, errInviteTruncated
	case errors.Is(err, pipelineinvite.ErrSignature):
		return c, errInviteSignature
	case errors.Is(err, pipelineinvite.ErrExpired):
		return c, errInviteExpired
	}
	return c, errInviteMalformed
}

type pipelineAccessOut struct {
	Allowed bool   `json:"allowed"`
	Role    string `json:"role,omitempty"` // "admin" | "member"
	Holder  string `json:"holder,omitempty"`
	Expires int64  `json:"expires,omitempty"`
	Reason  string `json:"reason,omitempty"` // human-readable lock reason
}

func (s *Server) pipelineClaims() (pipelineinvite.Claims, error) {
	tok := ""
	if s.cfg != nil {
		s.pipeSetup.cfgMu.Lock()
		tok = strings.TrimSpace(s.cfg.DomainFactory.Invite)
		s.pipeSetup.cfgMu.Unlock()
	}
	if tok == "" {
		return pipelineinvite.Claims{}, errors.New("Pipeline开发中")
	}
	return verifyPipelineInvite(tok, time.Now())
}

func (s *Server) pipelineAccess() pipelineAccessOut {
	c, err := s.pipelineClaims()
	if err != nil {
		return pipelineAccessOut{Reason: err.Error()}
	}
	return pipelineAccessOut{Allowed: true, Role: c.Role, Holder: c.Holder, Expires: c.Exp}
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

// requirePipelineAdmin guards invite management: only a console unlocked
// with an admin code may list, mint or remove member codes.
func (s *Server) requirePipelineAdmin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.pipelineClaims()
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error(), "code": "pipeline_locked"})
			return
		}
		if c.Role != pipelineinvite.RoleAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "只有超级邀请码开通的 console 能管理邀请码", "code": "pipeline_admin_only"})
			return
		}
		h(w, r)
	}
}

func (s *Server) handlePipelineAccessGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pipelineAccess())
}

// handlePipelineAccessRedeem verifies and stores a code (bare, link, or text
// containing it), replacing the stored one. A member code does not replace a
// valid admin code unless "force" is set, so opening a member link on the
// admin's own console (e.g. to test it) cannot silently drop admin rights.
func (s *Server) handlePipelineAccessRedeem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Invite string `json:"invite"`
		Force  bool   `json:"force"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	tok := extractInviteToken(req.Invite)
	c, err := verifyPipelineInvite(tok, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if cur, curErr := s.pipelineClaims(); curErr == nil && cur.Role == pipelineinvite.RoleAdmin && c.Role != pipelineinvite.RoleAdmin && !req.Force {
		out := s.pipelineAccess()
		out.Reason = "这台 console 已用超级邀请码开通，普通邀请码没有替换它"
		writeJSON(w, http.StatusOK, out)
		return
	}
	s.pipeSetup.cfgMu.Lock()
	s.cfg.DomainFactory.Invite = tok
	err = s.cfg.Save(s.cfgDir)
	s.pipeSetup.cfgMu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("save config: %v", err)})
		return
	}
	log.Printf("server: pipeline invite redeemed (role=%s id=%s)", c.Role, c.ID)
	writeJSON(w, http.StatusOK, s.pipelineAccess())
}

type pipelineInvitesOut struct {
	Self  string                `json:"self"` // this console's admin code
	Items []config.IssuedInvite `json:"items"`
}

func (s *Server) handlePipelineInvitesList(w http.ResponseWriter, r *http.Request) {
	s.pipeSetup.cfgMu.Lock()
	out := pipelineInvitesOut{Self: strings.TrimSpace(s.cfg.DomainFactory.Invite), Items: append([]config.IssuedInvite{}, s.cfg.DomainFactory.Issued...)}
	s.pipeSetup.cfgMu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// handlePipelineInviteCreate mints a member code with the member seed the
// stored admin code carries, and records it for the 邀请 tab.
func (s *Server) handlePipelineInviteCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Days int    `json:"days"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if n := []rune(name); len(n) > 40 {
		name = string(n[:40])
	}
	if req.Days < 0 || req.Days > 3650 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "有效期要在 0～3650 天之间（0 = 长期）"})
		return
	}
	c, err := s.pipelineClaims()
	if err != nil || len(c.MemberSeed) != ed25519.SeedSize {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "只有超级邀请码开通的 console 能生成邀请码", "code": "pipeline_admin_only"})
		return
	}
	now := time.Now()
	var exp int64
	if req.Days > 0 {
		exp = now.Add(time.Duration(req.Days) * 24 * time.Hour).Unix()
	}
	code, err := pipelineinvite.Mint(ed25519.NewKeyFromSeed(c.MemberSeed), pipelineinvite.RoleMember, exp, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	mc, _ := verifyPipelineInvite(code, now)
	item := config.IssuedInvite{ID: mc.ID, Name: name, Code: code, Created: now.Unix(), Expires: exp}
	s.pipeSetup.cfgMu.Lock()
	s.cfg.DomainFactory.Issued = append([]config.IssuedInvite{item}, s.cfg.DomainFactory.Issued...)
	err = s.cfg.Save(s.cfgDir)
	s.pipeSetup.cfgMu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("save config: %v", err)})
		return
	}
	log.Printf("server: pipeline member invite minted id=%s", item.ID)
	writeJSON(w, http.StatusOK, item)
}

// handlePipelineInviteDelete drops a record from the issued list. Codes are
// verified offline, so a code already handed out keeps working.
func (s *Server) handlePipelineInviteDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.pipeSetup.cfgMu.Lock()
	kept := s.cfg.DomainFactory.Issued[:0:0]
	found := false
	for _, it := range s.cfg.DomainFactory.Issued {
		if it.ID == id {
			found = true
			continue
		}
		kept = append(kept, it)
	}
	var err error
	if found {
		s.cfg.DomainFactory.Issued = kept
		err = s.cfg.Save(s.cfgDir)
	}
	s.pipeSetup.cfgMu.Unlock()
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "没有这条邀请码记录"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("save config: %v", err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
