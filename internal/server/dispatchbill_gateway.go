package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
)

// RFC-012 stage 1b consumer read leg (issue #176): the parent-task usage
// total is computed from the gateway's per-request correlation rows — the
// sum of UNIQUE requests — never by adding console-side aggregates on top.
// The console minted deterministic correlation ids (tracecontext.go), so
// the bill queries them back by id; rows that cannot be fetched leave the
// block marked source=unavailable and the console numbers stand alone.
// Nothing is ever estimated into the totals.

// gatewayUsage is the aggregated unique-request usage for one correlation
// id (or for a role/attempt group of them).
type gatewayUsage struct {
	Requests     int `json:"requests"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	CachedTokens int `json:"cached_tokens"`
}

func (u gatewayUsage) totalTokens() int {
	return u.InputTokens + u.OutputTokens
}

func addGatewayUsage(a, b gatewayUsage) gatewayUsage {
	return gatewayUsage{
		Requests:     a.Requests + b.Requests,
		InputTokens:  a.InputTokens + b.InputTokens,
		OutputTokens: a.OutputTokens + b.OutputTokens,
		CachedTokens: a.CachedTokens + b.CachedTokens,
	}
}

// gatewayCorrRow mirrors the correlation.Record JSON surface the gateway
// admin API returns (fields the bill needs only; metadata-only by
// construction on the gateway side).
type gatewayCorrRow struct {
	CorrelationID string `json:"correlation_id"`
	InputTokens   int    `json:"input_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	CachedTokens  int    `json:"cached_tokens"`
	StatusCode    int    `json:"status_code"`
}

// aggregateCorrRows folds raw rows into one usage bucket. Every row is one
// unique gateway request — the gateway already dedupes by request, so the
// sum here IS the unique-request sum (replaying the query changes nothing).
func aggregateCorrRows(rows []gatewayCorrRow) gatewayUsage {
	var u gatewayUsage
	for _, r := range rows {
		u.Requests++
		u.InputTokens += r.InputTokens
		u.OutputTokens += r.OutputTokens
		u.CachedTokens += r.CachedTokens
	}
	return u
}

// gatewayAttemptUsage is one worker attempt's gateway evidence plus the
// brain rows of the work item, kept separately per the stage 1b contract.
type gatewayBillUsage struct {
	Source   string                  `json:"source"` // gateway | unavailable
	Brain    gatewayUsage            `json:"brain"`
	Worker   gatewayUsage            `json:"worker"`
	Attempts map[string]gatewayUsage `json:"attempts"`
	Note     string                  `json:"note,omitempty"`
}

// queryGatewayCorrelation fetches the rows for one correlation id. A 503
// means the gateway's correlation store is disabled (correlation.enabled off)
// — reported as source=unavailable with a note, never an error.
func (s *Server) queryGatewayCorrelation(r *http.Request, corrID string) ([]gatewayCorrRow, string, error) {
	base := s.gatewayBase()
	code, data, err := s.gatewayAdminDo(r, base, http.MethodGet,
		"/admin/api/correlation/records/"+corrID, nil)
	if err != nil {
		return nil, "", err
	}
	if code == http.StatusServiceUnavailable {
		return nil, "correlation store disabled on gateway (correlation.enabled)", nil
	}
	if code != http.StatusOK {
		return nil, "", fmt.Errorf("gateway correlation query returned HTTP %d", code)
	}
	var out struct {
		Rows []gatewayCorrRow `json:"rows"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, "", fmt.Errorf("gateway correlation query returned invalid JSON")
	}
	return out.Rows, "", nil
}

// gatewayBillUsageFor queries every correlation id minted for this work
// item (one per worker attempt + the shared brain id) and aggregates the
// unique-request rows. Read leg only: any failure degrades to
// source=unavailable with the console-side bill untouched.
func (s *Server) gatewayBillUsageFor(r *http.Request, workItem string, maxAttempt int) gatewayBillUsage {
	out := gatewayBillUsage{Source: "gateway", Attempts: map[string]gatewayUsage{}}
	note := ""
	if rows, n, err := s.queryGatewayCorrelation(r, traceContext{WorkItem: workItem, Role: "brain"}.correlationID()); err != nil {
		out.Source, note = "unavailable", err.Error()
	} else if n != "" {
		out.Source, note = "unavailable", n
	} else {
		out.Brain = aggregateCorrRows(rows)
	}
	for a := 1; a <= maxAttempt; a++ {
		id := traceContext{WorkItem: workItem, Attempt: a, Role: "worker"}.correlationID()
		rows, n, err := s.queryGatewayCorrelation(r, id)
		switch {
		case err != nil:
			out.Source, note = "unavailable", err.Error()
		case n != "":
			out.Source, note = "unavailable", n
		default:
			u := aggregateCorrRows(rows)
			out.Worker = addGatewayUsage(out.Worker, u)
			out.Attempts[fmt.Sprintf("%d", a)] = u
		}
	}
	if out.Source != "gateway" {
		out.Brain, out.Worker, out.Attempts = gatewayUsage{}, gatewayUsage{}, map[string]gatewayUsage{}
		out.Note = note
		log.Printf("dispatch: bill %s gateway usage unavailable: %s", workItem, note)
		return out
	}
	log.Printf("dispatch: bill %s gateway usage: brain=%+v worker=%+v", workItem, out.Brain, out.Worker)
	return out
}
