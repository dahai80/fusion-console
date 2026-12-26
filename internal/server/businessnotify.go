package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Business notification constants: a fixed topic on the fusion-remote ntfy
// server (see fusion-remote docs/requests/2026-12-23-ntfy-topic-...). The
// publish token is secret material: env first, then the OS keychain, never
// config.json.
const (
	businessNtfyTopic        = "fusion-console-business"
	businessNtfyKeychainName = "fusion-console-ntfy"
	businessNtfyDefaultURL   = "https://ntfy.fusion-mlx.cn"
)

// businessNotifyCall records one notification for tests; production servers
// leave notifyCalls nil and notifications go straight to ntfy.
type businessNotifyCall struct {
	Kind    string
	Title   string
	Message string
}

// notifyBusiness pushes one pipeline notification to the fixed ntfy topic.
// Best effort by contract: an unconfigured or unreachable ntfy must never
// break the bid/builder flow it reports on — it logs and returns.
func (s *Server) notifyBusiness(kind, title, message string) {
	if s.notifyCalls != nil {
		s.notifyCalls = append(s.notifyCalls, businessNotifyCall{Kind: kind, Title: title, Message: message})
		return
	}
	token := strings.TrimSpace(os.Getenv("FUSION_CONSOLE_NTFY_TOKEN"))
	if token == "" {
		if s.lookupNtfyToken != nil {
			if v, err := s.lookupNtfyToken(businessNtfyKeychainName); err == nil {
				token = strings.TrimSpace(v)
			}
		} else {
			token = keychainTokenQuiet(businessNtfyKeychainName)
		}
	}
	if token == "" {
		log.Printf("server: business notify skipped kind=%s: no ntfy token (set FUSION_CONSOLE_NTFY_TOKEN or keychain %s)", kind, businessNtfyKeychainName)
		return
	}
	base := strings.TrimSpace(os.Getenv("FUSION_CONSOLE_NTFY_URL"))
	if base == "" {
		base = businessNtfyDefaultURL
	}
	payload, err := json.Marshal(map[string]string{
		"topic":   businessNtfyTopic,
		"title":   fmt.Sprintf("[fusion-console] %s", title),
		"message": message,
		"tags":    kind,
	})
	if err != nil {
		log.Printf("server: business notify marshal failed kind=%s err=%v", kind, err)
		return
	}
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodPost, base+"/"+businessNtfyTopic, bytes.NewReader(payload))
	if err != nil {
		log.Printf("server: business notify request failed kind=%s err=%v", kind, err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("server: business notify unreachable kind=%s err=%v", kind, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		log.Printf("server: business notify rejected kind=%s status=%d body=%s", kind, resp.StatusCode, string(body))
		return
	}
	log.Printf("server: business notify sent kind=%s topic=%s", kind, businessNtfyTopic)
}

// keychainTokenQuiet reads one secret from the macOS keychain; errors are
// returned as empty string so callers can degrade without logging noise.
func keychainTokenQuiet(service string) string {
	out, err := exec.Command("security", "find-generic-password", "-s", service, "-w").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
