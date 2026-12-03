// Command pipeline-invite mints Pipeline invite codes for fusion-console.
//
// The signing key (base64 Ed25519 seed) is read from the
// FUSION_PIPELINE_INVITE_KEY environment variable and never printed. The
// console verifies invites offline against the public key embedded in
// internal/server/pipelineaccess.go.
//
//	pipeline-invite -name alice -days 365     # print an invite link + code
//	pipeline-invite -genkey > /dev/null       # print a fresh public key; the
//	                                          # seed goes to -keyout (0600)
//	pipeline-invite -verify <code>            # decode and verify an invite
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	name := flag.String("name", "", "who the invite is for (shown in the console)")
	days := flag.Int("days", 365, "validity in days (0 = no expiry)")
	base := flag.String("url", "http://127.0.0.1:11480", "console base URL used in the printed link")
	genkey := flag.Bool("genkey", false, "generate a new signing key")
	keyout := flag.String("keyout", "", "with -genkey: file to write the base64 seed to (0600)")
	verify := flag.String("verify", "", "verify an invite code against the key in the environment")
	flag.Parse()

	if *genkey {
		if *keyout == "" {
			fail("-genkey needs -keyout <file>")
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fail(err.Error())
		}
		if err := os.WriteFile(*keyout, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
			fail(err.Error())
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return
	}

	priv := loadKey()
	if *verify != "" {
		tok := strings.TrimSpace(*verify)
		if i := strings.Index(tok, "fpi1."); i >= 0 {
			tok = tok[i:]
		}
		parts := strings.Split(strings.TrimPrefix(tok, "fpi1."), ".")
		if len(parts) != 2 {
			fail("malformed invite")
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[1])
		payload, _ := base64.RawURLEncoding.DecodeString(parts[0])
		ok := ed25519.Verify(priv.Public().(ed25519.PublicKey), []byte("fpi1."+parts[0]), sig)
		fmt.Printf("signature ok: %v\npayload: %s\n", ok, payload)
		return
	}

	if strings.TrimSpace(*name) == "" {
		fail("-name is required")
	}
	jti := make([]byte, 6)
	_, _ = rand.Read(jti)
	now := time.Now()
	inv := map[string]any{"sub": strings.TrimSpace(*name), "iat": now.Unix(), "jti": hex.EncodeToString(jti)}
	if *days > 0 {
		inv["exp"] = now.Add(time.Duration(*days) * 24 * time.Hour).Unix()
	}
	payload, _ := json.Marshal(inv)
	p64 := base64.RawURLEncoding.EncodeToString(payload)
	sig := ed25519.Sign(priv, []byte("fpi1."+p64))
	tok := "fpi1." + p64 + "." + base64.RawURLEncoding.EncodeToString(sig)
	fmt.Printf("code: %s\nlink: %s/?pipeline_invite=%s\n", tok, strings.TrimRight(*base, "/"), url.QueryEscape(tok))
}

func loadKey() ed25519.PrivateKey {
	raw := strings.TrimSpace(os.Getenv("FUSION_PIPELINE_INVITE_KEY"))
	if raw == "" {
		fail("FUSION_PIPELINE_INVITE_KEY is not set")
	}
	seed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		fail("FUSION_PIPELINE_INVITE_KEY is not a base64 Ed25519 seed")
	}
	return ed25519.NewKeyFromSeed(seed)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "pipeline-invite:", msg)
	os.Exit(2)
}
