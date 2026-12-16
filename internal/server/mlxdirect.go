//go:build dev_direct_mlx

// Dev-only direct-mlx chat fallback (spec 5.5): production builds dial
// fusion-gateway exclusively. Compile with -tags dev_direct_mlx to restore
// the legacy local-engine fallback for offline development. Excluded from
// the boundary scan by the build tag.
package server

import "time"

// mlxChatFallback returns a local fusion-mlx provider entry when the engine
// is opted in and answering; nil keeps the original error path.
func (s *Server) mlxChatFallback() *config.Provider {
	if !s.cfg.MLX.Enabled || !mlxSupported() || !s.mlxHealthy(500*time.Millisecond) {
		return nil
	}
	return s.mlxLocalProvider()
}

// mlxProvider synthesizes the local provider entry for fallback turns. Not
// persisted — it exists so buildProvider/one turn can target the engine.
func (s *Server) mlxProvider() *config.Provider {
	model := strings.TrimSpace(s.cfg.MLX.Model)
	if model == "" {
		model = "local"
	}
	return &config.Provider{
		ID:      "fusion-mlx",
		Name:    "fusion-mlx (local)",
		Type:    config.ProviderOpenAICompat,
		BaseURL: s.mlxBaseURL() + "/v1",
		Model:   model,
		Enabled: true,
	}
}

func (s *Server) mlxLocalProvider() *config.Provider { return s.mlxProvider() }
