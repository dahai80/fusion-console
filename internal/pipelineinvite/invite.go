// Package pipelineinvite encodes and verifies Pipeline invite codes.
//
// Two tiers:
//
//   - admin  — signed by the root key (held only by the maintainer). It unlocks
//     Pipeline and carries the member-signing seed, so the console holding it
//     can mint member codes on its own, offline.
//   - member — signed by the root key or the member key. It unlocks Pipeline
//     and nothing else.
//
// The member key is derived from the root seed (DeriveMemberSeed), so the
// maintainer keeps one secret; consoles embed both public keys.
//
// Wire format (v2): "fpi2." + base64url(body || ed25519 signature), where the
// signature covers "fpi2." || body and body is
//
//	[0]     role (1 = member, 2 = admin)
//	[1:5]   expiry, unix seconds, big endian (0 = never)
//	[5:11]  random id
//	[11:43] member-signing seed (admin only)
//
// v1 codes ("fpi1." + b64url(JSON) + "." + b64url(sig), root-signed) stay
// valid and count as member codes.
package pipelineinvite

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	PrefixV1 = "fpi1."
	PrefixV2 = "fpi2."

	RoleMember = "member"
	RoleAdmin  = "admin"

	roleByteMember = 1
	roleByteAdmin  = 2
	bodyLen        = 11
)

var (
	ErrMalformed = errors.New("malformed invite")
	ErrTruncated = errors.New("truncated invite")
	ErrSignature = errors.New("bad invite signature")
	ErrExpired   = errors.New("invite expired")
)

// Claims is a verified invite.
type Claims struct {
	Version    int
	Role       string
	Holder     string // v1 only: who the code was issued to
	Exp        int64  // unix; 0 = never
	ID         string // hex
	MemberSeed []byte // admin only
}

// DeriveMemberSeed derives the member-signing seed from the root seed.
func DeriveMemberSeed(rootSeed []byte) []byte {
	h := sha256.Sum256(append([]byte("fusion-pipeline-member-v1\x00"), rootSeed...))
	return h[:]
}

// maskLike mirrors the token shapes dashboards and chat logs redact
// (JWT-ish "eyJ…", "sk-…", GitHub tokens). A code containing one would be
// shown with a hole in it, so Mint rerolls the id until none appears.
var maskLike = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9_-]{12,}|gh[pousr]_[A-Za-z0-9]{16,}`)

// Mint signs a v2 code. For RoleAdmin, memberSeed must be the 32-byte
// member-signing seed; it rides inside the code.
func Mint(priv ed25519.PrivateKey, role string, exp int64, memberSeed []byte) (string, error) {
	var rb byte
	switch role {
	case RoleMember:
		rb = roleByteMember
	case RoleAdmin:
		rb = roleByteAdmin
		if len(memberSeed) != ed25519.SeedSize {
			return "", errors.New("admin invite needs the member seed")
		}
	default:
		return "", errors.New("unknown role")
	}
	if exp < 0 || exp > int64(^uint32(0)) {
		return "", errors.New("expiry out of range")
	}
	for i := 0; i < 256; i++ {
		body := make([]byte, bodyLen, bodyLen+ed25519.SeedSize)
		body[0] = rb
		binary.BigEndian.PutUint32(body[1:5], uint32(exp))
		if _, err := rand.Read(body[5:11]); err != nil {
			return "", err
		}
		if rb == roleByteAdmin {
			body = append(body, memberSeed...)
		}
		sig := ed25519.Sign(priv, append([]byte(PrefixV2), body...))
		tok := PrefixV2 + base64.RawURLEncoding.EncodeToString(append(body, sig...))
		if !maskLike.MatchString(tok) {
			return tok, nil
		}
	}
	return "", errors.New("could not mint a display-safe code")
}

// Extract pulls the code out of whatever the user pasted: the bare code, an
// invite link, or a message with the code inside. Line breaks inside the
// code (soft-wrapped copies on phones) are dropped.
func Extract(raw string) string {
	raw = strings.TrimSpace(raw)
	i := strings.Index(raw, PrefixV2)
	if j := strings.Index(raw, PrefixV1); j >= 0 && (i < 0 || j < i) {
		i = j
	}
	if i < 0 {
		return raw
	}
	var b strings.Builder
	for _, r := range raw[i:] {
		switch {
		case r == '\r' || r == '\n':
			continue
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '%', r == '…':
			b.WriteRune(r)
		default:
			return unescape(b.String())
		}
	}
	return unescape(b.String())
}

func unescape(s string) string {
	return strings.NewReplacer("%2E", ".", "%2e", ".", "%2D", "-", "%2d", "-", "%5F", "_", "%5f", "_").Replace(s)
}

// Verify checks a code against the accepted root and member public keys.
func Verify(tok string, rootKeys, memberKeys []ed25519.PublicKey, now time.Time) (Claims, error) {
	var c Claims
	if strings.Contains(tok, "…") || strings.Contains(tok, "...") {
		return c, ErrTruncated
	}
	switch {
	case strings.HasPrefix(tok, PrefixV2):
		return verifyV2(tok, rootKeys, memberKeys, now)
	case strings.HasPrefix(tok, PrefixV1):
		return verifyV1(tok, rootKeys, now)
	}
	return c, ErrMalformed
}

func anyVerifies(keys []ed25519.PublicKey, msg, sig []byte) bool {
	for _, k := range keys {
		if len(k) == ed25519.PublicKeySize && ed25519.Verify(k, msg, sig) {
			return true
		}
	}
	return false
}

func verifyV2(tok string, rootKeys, memberKeys []ed25519.PublicKey, now time.Time) (Claims, error) {
	var c Claims
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(tok, PrefixV2))
	if err != nil || len(raw) < bodyLen+ed25519.SignatureSize {
		return c, ErrMalformed
	}
	body, sig := raw[:len(raw)-ed25519.SignatureSize], raw[len(raw)-ed25519.SignatureSize:]
	msg := append([]byte(PrefixV2), body...)
	switch {
	case body[0] == roleByteAdmin && len(body) == bodyLen+ed25519.SeedSize:
		// Admin codes carry the member seed: only the root key may sign them.
		if !anyVerifies(rootKeys, msg, sig) {
			return c, ErrSignature
		}
		c.Role = RoleAdmin
		c.MemberSeed = append([]byte(nil), body[bodyLen:]...)
	case body[0] == roleByteMember && len(body) == bodyLen:
		if !anyVerifies(rootKeys, msg, sig) && !anyVerifies(memberKeys, msg, sig) {
			return c, ErrSignature
		}
		c.Role = RoleMember
	default:
		return c, ErrMalformed
	}
	c.Version = 2
	c.Exp = int64(binary.BigEndian.Uint32(body[1:5]))
	c.ID = hex.EncodeToString(body[5:11])
	if c.Exp > 0 && now.Unix() > c.Exp {
		return c, ErrExpired
	}
	return c, nil
}

func verifyV1(tok string, rootKeys []ed25519.PublicKey, now time.Time) (Claims, error) {
	var c Claims
	rest := strings.TrimPrefix(tok, PrefixV1)
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 || dot == len(rest)-1 {
		return c, ErrMalformed
	}
	p64, s64 := rest[:dot], rest[dot+1:]
	payload, err := base64.RawURLEncoding.DecodeString(p64)
	if err != nil {
		return c, ErrMalformed
	}
	sig, err := base64.RawURLEncoding.DecodeString(s64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return c, ErrMalformed
	}
	if !anyVerifies(rootKeys, []byte(PrefixV1+p64), sig) {
		return c, ErrSignature
	}
	var p struct {
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
		Jti string `json:"jti"`
	}
	if json.Unmarshal(payload, &p) != nil || strings.TrimSpace(p.Sub) == "" {
		return c, ErrMalformed
	}
	c = Claims{Version: 1, Role: RoleMember, Holder: p.Sub, Exp: p.Exp, ID: p.Jti}
	if c.Exp > 0 && now.Unix() > c.Exp {
		return c, ErrExpired
	}
	return c, nil
}
