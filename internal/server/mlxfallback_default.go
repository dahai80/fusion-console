package server

import "github.com/dahai80/fusion-console/internal/config"

// mlxChatFallback is a no-op in production builds: fusion-gateway is the
// only inference path (spec 5.5). The dev_direct_mlx build tag swaps in the
// legacy direct-mlx fallback for offline development.
func (s *Server) mlxChatFallback() *config.Provider {
	return nil
}
