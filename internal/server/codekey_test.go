package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

func TestCodeKeyEnvAnthropicCarriesFusionFamily(t *testing.T) {
	prov := &config.Provider{Type: config.ProviderAnthropic, BaseURL: "https://anth.example", Model: "glm-5"}
	env, err := codeKeyEnv(prov, "sk-test-anthropic")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"ANTHROPIC_BASE_URL":   "https://anth.example",
		"ANTHROPIC_AUTH_TOKEN": "sk-test-anthropic",
		"ANTHROPIC_MODEL":      "glm-5",
		"FUSION_BASE_URL":      "https://anth.example",
		"FUSION_AUTH_TOKEN":    "sk-test-anthropic",
		"FUSION_CLIENT_KEY":    "sk-test-anthropic",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env[%s] = %q want %q", k, env[k], v)
		}
	}
}

func TestCodeKeyEnvGatewayStripsV1ForFusionBase(t *testing.T) {
	prov := &config.Provider{Type: config.ProviderGateway, BaseURL: "http://127.0.0.1:11432/v1/"}
	env, err := codeKeyEnv(prov, "sk-test-gw")
	if err != nil {
		t.Fatal(err)
	}
	if env["FUSION_BASE_URL"] != "http://127.0.0.1:11432" {
		t.Errorf("FUSION_BASE_URL = %q", env["FUSION_BASE_URL"])
	}
	if env["FUSION_AUTH_TOKEN"] != "sk-test-gw" || env["FUSION_CLIENT_KEY"] != "sk-test-gw" {
		t.Errorf("FUSION credential family missing: %v", env)
	}
	if env["OPENAI_BASE_URL"] != "http://127.0.0.1:11432/v1/" || env["OPENAI_API_KEY"] != "sk-test-gw" {
		t.Errorf("OPENAI family changed: %v", env)
	}
}

func TestCodeKeyEnvOpenAICompatHasNoFusionFamily(t *testing.T) {
	prov := &config.Provider{Type: config.ProviderOpenAICompat, BaseURL: "https://oai.example/v1"}
	env, err := codeKeyEnv(prov, "sk-test-oai")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range fusionCodeEnvNames {
		if _, ok := env[k]; ok {
			t.Errorf("openai_compat must not set %s", k)
		}
	}
	if env["OPENAI_API_KEY"] != "sk-test-oai" {
		t.Errorf("OPENAI_API_KEY = %q", env["OPENAI_API_KEY"])
	}
}

func TestCodeKeyEnvRejectsUnknownType(t *testing.T) {
	if _, err := codeKeyEnv(&config.Provider{Type: "bogus"}, "k"); err == nil {
		t.Fatal("expected error for non-injectable provider type")
	}
}

func TestMergeCodeKeyEnvKeepsOtherKeysAndClearsStaleFusion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path, err := fusionCodeSettingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"model":"keep-me","env":{"KEEP":"1","FUSION_BASE_URL":"https://old","FUSION_AUTH_TOKEN":"old","FUSION_CLIENT_KEY":"old"}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if !codeKeyConfigured() {
		t.Fatal("FUSION_* credentials should count as configured")
	}

	env, _ := codeKeyEnv(&config.Provider{Type: config.ProviderOpenAICompat, BaseURL: "https://oai"}, "sk-new")
	names, err := mergeCodeKeyEnv(path, env)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "OPENAI_API_KEY" || names[1] != "OPENAI_BASE_URL" {
		t.Errorf("names = %v", names)
	}
	data, _ := os.ReadFile(path)
	var got struct {
		Model string            `json:"model"`
		Env   map[string]string `json:"env"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "keep-me" || got.Env["KEEP"] != "1" {
		t.Errorf("unrelated settings lost: %s", data)
	}
	for _, k := range fusionCodeEnvNames {
		if _, ok := got.Env[k]; ok {
			t.Errorf("stale %s survived rebind: %s", k, data)
		}
	}

	env, _ = codeKeyEnv(&config.Provider{Type: config.ProviderAnthropic, BaseURL: "https://anth"}, "sk-anth")
	if _, err := mergeCodeKeyEnv(path, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	got.Env = nil
	_ = json.Unmarshal(data, &got)
	if got.Env["FUSION_CLIENT_KEY"] != "sk-anth" || got.Env["FUSION_BASE_URL"] != "https://anth" {
		t.Errorf("anthropic rebind did not write FUSION_*: %s", data)
	}
}
