package server

import (
	"context"
	"log"
)

// analyzeBusinessLeadDaemon runs the analyst leg for one lead through the
// domain-factory daemon. Daemon mode only: the daemon scores the raw intake,
// drafts the quote, and owns the quote_drafted transition — the console
// never spawns the legacy analyst script, never re-drafts the quote, and
// never stage.puts quote_drafted behind the daemon's back. Skip
// recommendations and RPC errors stay visible: the caller decides the
// auto-reject leg and surfaces failures verbatim.
func (s *Server) analyzeBusinessLeadDaemon(ctx context.Context, canonicalID string) (leadAnalyzeResult, error) {
	res, err := s.domainFactory.leadAnalyze(canonicalID)
	if err != nil {
		log.Printf("server: business analyst daemon leg failed canonical=%s err=%v", canonicalID, err)
		return res, err
	}
	log.Printf("server: business analyst daemon leg canonical=%s stage=%s tier=%s recommendation=%s source=%s",
		canonicalID, res.Stage, res.FitTier, res.Recommendation, res.Source)
	return res, nil
}
