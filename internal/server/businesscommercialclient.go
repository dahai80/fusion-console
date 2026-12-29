package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"github.com/dahai80/fusion-console/internal/config"
)

// V2.2.1 commercial workbench routes: a thin authenticated proxy in front of
// the domain-factory commercial RPC plane. The console stores no commercial state
// of its own — every route forwards to the daemon and returns its answer.
// Reads may degrade to {"source":"offline"} on transport failure; mutations
// always fail visible (502 with the daemon message), never an offline/demo
// envelope (same semantics as the pipeline routes).

// businessRoute maps one console route onto its domain-factory RPC method.
type businessRoute struct {
	pattern  string
	rpc      string
	mutation bool
}

// intentKinds maps the console's kind field onto the per-kind domain-factory
// intent-create RPCs. Unknown kinds are rejected locally (400) and never
// proxied.
var intentKinds = map[string]string{
	"bid":      "commercial.bid",
	"delivery": "commercial.delivery",
	"external": "commercial.external_action",
}

var businessRoutes = []businessRoute{
	{"GET /api/business/policy", "policy.authorize", false},
	{"POST /api/business/intent", "", true}, // kind-dispatched
	{"POST /api/business/intent/transition", "commercial.transition", true},
	{"GET /api/business/operation", "operation.get", false},
	{"POST /api/business/operation/reserve", "operation.reserve", true},
	{"GET /api/business/operation/preflight", "operation.preflight", false},
	{"POST /api/business/operation/dispatch", "operation.begin_dispatch", true},
	{"POST /api/business/operation/manual", "operation.begin_manual_handoff", true},
	{"POST /api/business/operation/reconcile", "operation.reconcile", true},
	{"POST /api/business/compliance/scan", "compliance.scan", true},
	{"POST /api/business/compliance/approve", "compliance.approve", true},
	{"POST /api/business/compliance/recheck", "compliance.recheck", true},
	{"GET /api/business/ownership", "ownership.get", false},
	{"POST /api/business/ownership/issue", "ownership.issue", true},
	{"GET /api/business/ledger/available", "ledger.available", false},
	{"POST /api/business/ledger/reserve", "ledger.reserve", true},
	{"POST /api/business/ledger/settle", "ledger.settle", true},
	{"POST /api/business/ledger/release", "ledger.release", true},
	{"POST /api/business/ledger/payment_fact", "ledger.payment_fact", true},
	// Production (V2.2.1 Task 19): frozen-version registration and run
	// lifecycle proxy. Registration is a mutation; lookup is a read.
	{"POST /api/business/production/register", "commercial.register_production", true},
	{"GET /api/business/production/lookup", "production.lookup", false},
	{"GET /api/business/report", "business.report", false},
}

// businessTenant resolves the configured commercial tenant. Empty config
// defaults to "default" so a console without an explicit tenant still
// validates (fail closed on mismatch, never proxy cross-tenant).
func businessTenant(cfg *config.Config) string {
	if cfg != nil && cfg.DomainFactory.TenantID != "" {
		return cfg.DomainFactory.TenantID
	}
	return "default"
}

// businessLocalReject validates tenant and platform before anything is
// proxied: a request whose tenant_id differs from the configured tenant is a
// 403 (never forwarded); platform "upwork" is out of scope for the whole
// console (400). tenant_id must be present — silence is not consent.
func businessLocalReject(tenant string, params map[string]any) (int, string) {
	raw, ok := params["tenant_id"]
	if !ok {
		return http.StatusBadRequest, "tenant_id is required on every /api/business request"
	}
	got, _ := raw.(string)
	if got == "" {
		return http.StatusBadRequest, "tenant_id must be a non-empty string"
	}
	if got != tenant {
		return http.StatusForbidden, "tenant_id does not match this console's configured tenant"
	}
	if p, ok := params["platform"].(string); ok && strings.EqualFold(p, "upwork") {
		return http.StatusBadRequest, "platform upwork is not supported by this console"
	}
	return 0, ""
}

// readBusinessParams pulls query parameters into the params map for GET
// routes (the daemon receives one flat params object either way).
func readBusinessParams(r *http.Request) map[string]any {
	params := map[string]any{}
	for k, vs := range r.URL.Query() {
		if len(vs) > 0 {
			params[k] = vs[0]
		}
	}
	return params
}

// handleBusinessRoute returns the handler for one table entry. kind-routed
// intent creation dispatches on the body's kind field before validation so
// an unknown kind is rejected without touching the daemon.
func (s *Server) handleBusinessRoute(route businessRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		params := map[string]any{}
		if r.Method == http.MethodGet {
			params = readBusinessParams(r)
		} else {
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
				return
			}
		}
		method := route.rpc
		// P5 cutover (fusion-identity#137) + P7 gated deletion: the ownership
		// routes answer ONLY from the identity plane. The legacy domain-factory
		// proxy is gone — domain-factory unregistered the lease verbs (P5 kept
		// declare/get only), so the fallback proxied a dead -32601 route.
		// Unconfigured identity fails visible instead.
		if route.rpc == "ownership.get" || route.rpc == "ownership.issue" {
			s.handleIdentityOwnership(w, route.rpc == "ownership.issue", params)
			return
		}
		if route.rpc == "" {
			kind, _ := params["kind"].(string)
			mapped, ok := intentKinds[kind]
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"error": "kind must be one of bid, delivery, external",
				})
				return
			}
			method = mapped
			delete(params, "kind")
		}
		if code, msg := businessLocalReject(businessTenant(s.cfg), params); code != 0 {
			log.Printf("server: business rpc %s rejected locally (%d): %s", method, code, msg)
			writeJSON(w, code, map[string]string{"error": msg})
			return
		}
		var result map[string]any
		err := s.domainFactory.call(method, params, &result)
		if err != nil {
			if route.mutation {
				pipelineMutationError(w, err)
				return
			}
			pipelineStateFailure(w, err)
			return
		}
		if result == nil {
			result = map[string]any{}
		}
		writeJSON(w, http.StatusOK, result)
	}
}

// registerBusinessRoutes wires the commercial workbench routes (called from
// the route table in server.go, before the SPA fallback).
func (s *Server) registerBusinessRoutes(m *http.ServeMux) {
	for _, route := range businessRoutes {
		m.HandleFunc(route.pattern, s.auth.Require(s.handleBusinessRoute(route)))
	}
}
