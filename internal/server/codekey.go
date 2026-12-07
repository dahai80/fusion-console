// First-open wiring for the fusion-code integration: bind one of the
// console's configured providers to fusion-code by writing its
// ~/.fusion-code/settings.json env block (the same env family the
// orchestrator injects for worker dispatch). The key itself never leaves
// the keychain → settings file path; it is never logged or returned.
package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dahai80/fusion-console/internal/config"
)

// fusionCodeSettingsPath is the settings file fusion-code reads env from.
func fusionCodeSettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".fusion-code", "settings.json"), nil
}

// codeKeyEnvNames are the env vars that count as "an API key is configured".
// FUSION_AUTH_TOKEN / FUSION_CLIENT_KEY are what the fusion-code CLI itself
// authenticates with (see fusionCodeEnv in orchestrator.go).
var codeKeyEnvNames = []string{"FUSION_AUTH_TOKEN", "FUSION_CLIENT_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"}

// fusionCodeEnvNames is the FUSION_* family codeKeyEnv writes. A rebind
// clears whatever of it the new provider does not set, because fusion-code
// reads these first and a stale pair would keep it on the old provider.
var fusionCodeEnvNames = []string{"FUSION_BASE_URL", "FUSION_AUTH_TOKEN", "FUSION_CLIENT_KEY"}

var errCodeKeyNotInjectable = errors.New("provider type is not injectable")

// codeKeyConfigured reports whether fusion-code's settings.json env already
// carries an API key (set by the console or by hand).
func codeKeyConfigured() bool {
	path, err := fusionCodeSettingsPath()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var settings struct {
		Env map[string]string `json:"env"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return false
	}
	for _, name := range codeKeyEnvNames {
		if settings.Env[name] != "" {
			return true
		}
	}
	return false
}

// codeKeyEnv builds the settings.json env block that binds prov to
// fusion-code. fusion-code is a claude fork whose seam client ignores
// ANTHROPIC_* entirely: it dials FUSION_BASE_URL and authenticates with
// FUSION_CLIENT_KEY (x-api-key) / FUSION_AUTH_TOKEN (Bearer), so the
// Anthropic-protocol paths carry that family alongside ANTHROPIC_* — the
// same mapping the orchestrator's providerEnv applies to fusion-code workers.
func codeKeyEnv(prov *config.Provider, key string) (map[string]string, error) {
	env := map[string]string{}
	switch prov.Type {
	case config.ProviderAnthropic:
		env["ANTHROPIC_BASE_URL"] = prov.BaseURL
		env["ANTHROPIC_AUTH_TOKEN"] = key
		if prov.Model != "" {
			env["ANTHROPIC_MODEL"] = prov.Model
		}
		fusionCodeEnv(env, prov.BaseURL, key)
	case config.ProviderGateway:
		env["OPENAI_BASE_URL"] = prov.BaseURL
		env["OPENAI_API_KEY"] = key
		if prov.Model != "" {
			env["OPENAI_MODEL"] = prov.Model
		}
		// The gateway is dual-protocol on one base URL; fusion-code speaks
		// the Anthropic protocol and appends /v1/messages itself, so strip
		// the OpenAI-style /v1 suffix the provider config carries.
		base := strings.TrimSuffix(strings.TrimSuffix(prov.BaseURL, "/"), "/v1")
		fusionCodeEnv(env, base, key)
	case config.ProviderOpenAICompat:
		// OpenAI-only endpoint: fusion-code cannot reach it over the
		// Anthropic protocol, so no FUSION_* family (the orchestrator
		// refuses this pairing for the same reason).
		env["OPENAI_BASE_URL"] = prov.BaseURL
		env["OPENAI_API_KEY"] = key
		if prov.Model != "" {
			env["OPENAI_MODEL"] = prov.Model
		}
	default:
		return nil, errCodeKeyNotInjectable
	}
	return env, nil
}

// handleCodeKey binds a console provider to fusion-code: POST
// {"provider_id": "..."} resolves the provider + keychain key and merges the
// matching env family into ~/.fusion-code/settings.json.
func (s *Server) handleCodeKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID string `json:"provider_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ProviderID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body: provider_id required"})
		return
	}
	var prov *config.Provider
	for i := range s.cfg.Provider {
		if s.cfg.Provider[i].ID == req.ProviderID {
			prov = &s.cfg.Provider[i]
		}
	}
	if prov == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown provider"})
		return
	}
	if !prov.Enabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider is disabled"})
		return
	}
	key, err := config.GetAPIKey(prov.APIKeyID)
	if err != nil || key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider has no stored API key"})
		return
	}

	env, err := codeKeyEnv(prov, key)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	path, err := fusionCodeSettingsPath()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	names, err := mergeCodeKeyEnv(path, env)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("server: fusion-code key bound to provider %s (env: %v)", prov.ID, names)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "env_vars": names})
}

// mergeCodeKeyEnv merges env into the settings file's env block, keeping
// every other key, and returns the written names (sorted). FUSION_* names
// the new binding does not set are removed so fusion-code cannot keep
// dialing a previously bound provider.
func mergeCodeKeyEnv(path string, env map[string]string) ([]string, error) {
	settings := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &settings) != nil {
			return nil, errors.New("settings.json is not valid JSON — fix it by hand first")
		}
	}
	envBlock, _ := settings["env"].(map[string]any)
	if envBlock == nil {
		envBlock = map[string]any{}
	}
	for _, name := range fusionCodeEnvNames {
		if _, ok := env[name]; !ok {
			delete(envBlock, name)
		}
	}
	names := make([]string, 0, len(env))
	for name, value := range env {
		envBlock[name] = value
		names = append(names, name)
	}
	sort.Strings(names)
	settings["env"] = envBlock
	encoded, err := json.MarshalIndent(settings, "", "    ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		return nil, err
	}
	return names, nil
}
