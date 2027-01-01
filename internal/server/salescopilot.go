package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"
)

// Sales Copilot proxy: an authenticated thin proxy over the domain-factory
// sales RPC plane. The console stores no sales state of its own — every
// route forwards to the daemon and returns its answer. The surface belongs
// to the authenticated Business workbench (never the invite-gated Pipeline
// namespace), makes NO Freelancer writes, and mark_sent is an operator
// attestation only — no upstream receipt exists.

const (
	salesRequestBodyLimit  = 128 * 1024
	salesGenerationTimeout = 120 * time.Second
)

// salesGenerationHTTPClient carries the LLM-latency generation POSTs
// (reply.draft, pitch.refine); the shared control-plane client keeps its
// 10s cap for everything else.
var salesGenerationHTTPClient = &http.Client{Timeout: salesGenerationTimeout}

// salesHTTPClientFor picks the transport for one sales RPC.
func salesHTTPClientFor(rpc string) *http.Client {
	if rpc == "sales.reply.draft" || rpc == "sales.pitch.refine" {
		return salesGenerationHTTPClient
	}
	return domainFactoryHTTPClient
}

// salesCopilotRoute maps one console route onto its domain-factory RPC
// method. decode builds the documented params struct with strict
// unknown-field rejection; get routes read query params instead.
type salesCopilotRoute struct {
	pattern  string
	rpc      string
	mutation bool
	get      bool
	decode   func(body []byte) (any, error)
}

func salesDecode[T any](body []byte) (any, error) {
	var req T
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	return req, nil
}

type salesThreadAppendReq struct {
	CanonicalID       string `json:"canonical_id"`
	Direction         string `json:"direction"`
	Body              string `json:"body"`
	UpstreamMessageID string `json:"upstream_message_id,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
}

type salesReplyDraftReq struct {
	CanonicalID string `json:"canonical_id"`
	Capability  string `json:"capability"`
	PlaybookID  string `json:"playbook_id,omitempty"`
	Instruction string `json:"instruction,omitempty"`
}

type salesReplyUpdateReq struct {
	CanonicalID       string  `json:"canonical_id"`
	DraftID           string  `json:"draft_id"`
	Body              *string `json:"body,omitempty"`
	RequiresRequote   *bool   `json:"requires_requote,omitempty"`
	RequoteResolution string  `json:"requote_resolution,omitempty"`
	ExpectedVersion   int     `json:"expected_version"`
}

type salesReplyMarkSentReq struct {
	CanonicalID     string `json:"canonical_id"`
	DraftID         string `json:"draft_id"`
	ExpectedVersion int    `json:"expected_version"`
}

type salesPitchRefineReq struct {
	CanonicalID    string `json:"canonical_id"`
	BaseRevisionID int64  `json:"base_revision_id"`
}

type salesQuoteReviseReq struct {
	CanonicalID    string          `json:"canonical_id"`
	Kind           string          `json:"kind"`
	Amount         float64         `json:"amount"`
	Currency       string          `json:"currency"`
	DurationDays   int             `json:"duration_days"`
	EstimatedCost  float64         `json:"estimated_cost,omitempty"`
	Pitch          string          `json:"pitch"`
	Rationale      string          `json:"rationale,omitempty"`
	SalesBrief     json.RawMessage `json:"sales_brief,omitempty"`
	ApprovedBy     string          `json:"approved_by,omitempty"`
	BaseRevisionID int64           `json:"base_revision_id"`
}

type salesOutcomeRecordReq struct {
	CanonicalID        string  `json:"canonical_id"`
	Outcome            string  `json:"outcome"`
	ActualAmount       float64 `json:"actual_amount,omitempty"`
	ActualCurrency     string  `json:"actual_currency,omitempty"`
	ActualDurationDays int     `json:"actual_duration_days,omitempty"`
	Source             string  `json:"source,omitempty"`
	OccurredAt         string  `json:"occurred_at"`
}

type salesLearningRollbackReq struct {
	Capability string `json:"capability"`
	ProfileID  string `json:"profile_id"`
}

var salesCopilotRoutes = []salesCopilotRoute{
	{"GET /api/team/business/sales/thread", "sales.thread.get", false, true, nil},
	{"GET /api/team/business/sales/learning", "sales.learning.get", false, true, nil},
	{"POST /api/team/business/sales/thread/append", "sales.thread.append", true, false, salesDecode[salesThreadAppendReq]},
	{"POST /api/team/business/sales/reply/draft", "sales.reply.draft", true, false, salesDecode[salesReplyDraftReq]},
	{"POST /api/team/business/sales/reply/update", "sales.reply.update", true, false, salesDecode[salesReplyUpdateReq]},
	{"POST /api/team/business/sales/reply/mark_sent", "sales.reply.mark_sent", true, false, salesDecode[salesReplyMarkSentReq]},
	{"POST /api/team/business/sales/pitch/refine", "sales.pitch.refine", true, false, salesDecode[salesPitchRefineReq]},
	{"POST /api/team/business/sales/quote/revise", "sales.quote.revise", true, false, salesDecode[salesQuoteReviseReq]},
	{"POST /api/team/business/sales/outcome", "sales.outcome.record", true, false, salesDecode[salesOutcomeRecordReq]},
	{"POST /api/team/business/sales/learning/rollback", "sales.learning.rollback", true, false, salesDecode[salesLearningRollbackReq]},
}

// salesCanonicalOf extracts the canonical id for logging without ever
// logging message bodies, credentials, or evidence contents.
func salesCanonicalOf(params any) string {
	raw, err := json.Marshal(params)
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	c, _ := m["canonical_id"].(string)
	return c
}

func (s *Server) handleSalesCopilotRoute(route salesCopilotRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var params any
		if route.get {
			m := map[string]string{}
			for _, k := range []string{"canonical_id", "capability"} {
				if v := r.URL.Query().Get(k); v != "" {
					m[k] = v
				}
			}
			params = m
		} else {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, salesRequestBodyLimit))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request body too large or unreadable"})
				return
			}
			p, derr := route.decode(body)
			if derr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request: " + derr.Error()})
				return
			}
			params = p
		}
		var result map[string]any
		var err error
		if s.domainFactory == nil {
			err = errors.New("domain-factory integration is not enabled")
		} else {
			err = s.domainFactory.salesCall(r.Context(), route.rpc, params, &result)
		}
		if err != nil {
			log.Printf("server: sales copilot %s canonical=%q failed: %v", route.rpc, salesCanonicalOf(params), err)
			if route.mutation {
				pipelineMutationError(w, err)
			} else {
				pipelineStateFailure(w, err)
			}
			return
		}
		log.Printf("server: sales copilot %s canonical=%q ok", route.rpc, salesCanonicalOf(params))
		writeJSON(w, http.StatusOK, result)
	}
}

// registerSalesCopilotRoutes wires the Sales Copilot proxy routes (called
// from the route table in server.go, before the SPA fallback).
func (s *Server) registerSalesCopilotRoutes(m *http.ServeMux) {
	for _, route := range salesCopilotRoutes {
		m.HandleFunc(route.pattern, s.auth.Require(s.handleSalesCopilotRoute(route)))
	}
}
