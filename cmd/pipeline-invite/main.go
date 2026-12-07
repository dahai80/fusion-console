// Command pipeline-invite mints Pipeline invite codes for fusion-console.
//
// The root signing key (base64 Ed25519 seed) is read from the
// FUSION_PIPELINE_INVITE_KEY environment variable and never printed. The
// console verifies codes offline against the public keys embedded in
// internal/server/pipelineaccess.go (see internal/pipelineinvite for the
// format and the two tiers).
//
//	pipeline-invite -role admin  -days 0      # admin code: unlocks + mints member codes
//	pipeline-invite -role member -days 365    # member code: unlocks Pipeline only
//	pipeline-invite -pubkeys                  # print the root and member public keys
//	pipeline-invite -genkey -keyout <file>    # new root key; prints its public key
//	pipeline-invite -verify <code>            # decode and verify a code
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/pipelineinvite"
)

func main() {
	role := flag.String("role", pipelineinvite.RoleMember, "admin | member")
	days := flag.Int("days", 365, "validity in days (0 = no expiry)")
	base := flag.String("url", "http://127.0.0.1:11480", "console base URL used in the printed link")
	genkey := flag.Bool("genkey", false, "generate a new root signing key")
	keyout := flag.String("keyout", "", "with -genkey: file to write the base64 seed to (0600)")
	pubkeys := flag.Bool("pubkeys", false, "print the root and member public keys for the key in the environment")
	verify := flag.String("verify", "", "verify a code against the key in the environment")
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

	root := loadKey()
	memberSeed := pipelineinvite.DeriveMemberSeed(root.Seed())
	member := ed25519.NewKeyFromSeed(memberSeed)
	rootPub, memberPub := root.Public().(ed25519.PublicKey), member.Public().(ed25519.PublicKey)

	if *pubkeys {
		fmt.Printf("root:   %s\nmember: %s\n", base64.StdEncoding.EncodeToString(rootPub), base64.StdEncoding.EncodeToString(memberPub))
		return
	}
	if *verify != "" {
		c, err := pipelineinvite.Verify(pipelineinvite.Extract(*verify), []ed25519.PublicKey{rootPub}, []ed25519.PublicKey{memberPub}, time.Now())
		if err != nil {
			fail(err.Error())
		}
		fmt.Printf("ok: v%d role=%s id=%s exp=%d holder=%s\n", c.Version, c.Role, c.ID, c.Exp, c.Holder)
		return
	}

	var exp int64
	if *days > 0 {
		exp = time.Now().Add(time.Duration(*days) * 24 * time.Hour).Unix()
	}
	var seed []byte
	if *role == pipelineinvite.RoleAdmin {
		seed = memberSeed
	}
	tok, err := pipelineinvite.Mint(root, *role, exp, seed)
	if err != nil {
		fail(err.Error())
	}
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
