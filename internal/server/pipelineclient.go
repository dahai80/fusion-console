// DomainFactory client: per-call JSON-RPC 2.0 proxy calls to the domain-factory
// daemon. P7 cutover (domain-factory#27): the RPC plane rides the gateway's
// registered /svc/domain-factory route (loopback TCP control plane) instead of
// dialing the daemon UDS directly — one JSON-RPC request per HTTP POST, the
// numeric error codes pass through verbatim. error.code is a JSON number on
// the domain-factory wire, so pipelineRPCError decodes it as int — unlike the
// internal/harness sidecar whose rpcError.Code is a string taxonomy.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

const (
	domainFactoryCallTimeout = 10 * time.Second
)

// domainFactoryHTTPClient is the shared transport for control-plane calls (no
// streaming — one request, one response, bounded by domainFactoryCallTimeout).
var domainFactoryHTTPClient = &http.Client{Timeout: domainFactoryCallTimeout}

// domainFactoryClient issues per-call RPCs at the domain-factory daemon. Calls are
// serialized: the daemon serves its surface serially, so concurrent proxy
// handlers would only queue at the upstream.
type domainFactoryClient struct {
	mu  sync.Mutex
	cfg *config.Config

	// genMu serializes only the long-latency sales generation POSTs
	// (reply.draft, pitch.refine); control-plane calls keep mu so a
	// 120s generation never queues ordinary reads behind it. The daemon's
	// HTTP plane serves requests concurrently, so this split is safe.
	genMu sync.Mutex

	// Read-through cache for the two heavy list reads (lead.export is a
	// multi-megabyte projection at live scale and one page load used to
	// trigger it two or three times). TTL is short on purpose: gate
	// decisions and approval lists are never cached, so the operator's own
	// writes stay visible; only the lead/project snapshots may lag by the
	// TTL. Errors are never cached — a downed daemon keeps failing visible.
	cacheMu          sync.Mutex
	exportTTL        time.Duration
	exportAt         time.Time
	exportCached     bool
	exportRefreshing bool
	exportCache      leadExportResult
	projectsTTL      time.Duration
	projectsAt       time.Time
	projectsCached   bool
	projectsCache    []projectRow
}

// domainFactoryReadCacheTTL bounds how long the console may serve a cached
// lead.export / project.list snapshot.
const domainFactoryReadCacheTTL = 20 * time.Second

// pipelineRPCError is a domain-factory JSON-RPC error response. Code carries the
// numeric error.code from the wire; method is filled by call() for the
// Error() line.
type pipelineRPCError struct {
	Code    int
	Message string
	method  string
}

func (e *pipelineRPCError) Error() string {
	return fmt.Sprintf("domain-factory rpc %s: code %d: %s", e.method, e.Code, e.Message)
}

// domainFactorySocketPath resolves the daemon socket: FUSION_DOMAIN_FACTORY_SOCKET env
// first, then the config value, then the daemon's default layout. P7: only
// the daemon lifecycle layer (health/start-stop) still dials the socket —
// RPC traffic rides the gateway route via domainFactoryURL.
func domainFactorySocketPath(cfg *config.Config) string {
	if p := strings.TrimSpace(os.Getenv("FUSION_DOMAIN_FACTORY_SOCKET")); p != "" {
		return expandSocketPath(p)
	}
	if cfg != nil && strings.TrimSpace(cfg.DomainFactory.SocketPath) != "" {
		return expandSocketPath(cfg.DomainFactory.SocketPath)
	}
	return expandSocketPath(config.DefaultDomainFactorySocketPath)
}

// domainFactoryURL resolves the gateway control-plane endpoint for RPC calls:
// FUSION_DOMAIN_FACTORY_URL env, then the config value, then the registered
// gateway service route.
func domainFactoryURL(cfg *config.Config) string {
	if p := strings.TrimSpace(os.Getenv("FUSION_DOMAIN_FACTORY_URL")); p != "" {
		return p
	}
	if cfg != nil && strings.TrimSpace(cfg.DomainFactory.URL) != "" {
		return cfg.DomainFactory.URL
	}
	return config.DefaultDomainFactoryGatewayURL
}

// expandSocketPath resolves a leading ~ against the user's home directory.
func expandSocketPath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// call performs one JSON-RPC 2.0 round trip over the gateway's registered
// domain-factory route (P7 cutover): one request per HTTP POST body, one
// response per reply, numeric error codes passed through verbatim. No _auth
// injection: domain-factory has no auth; the stored gateway key is presented so
// auth-enabled gateways accept the call. result may be nil when the caller
// ignores the payload; RPC-level failures return *pipelineRPCError.
func (c *domainFactoryClient) call(method string, params any, result any) error {
	return c.callWithClient(context.Background(), method, params, result, domainFactoryHTTPClient)
}

// salesCall is the Sales Copilot RPC adapter: ctx-aware so the generation
// POSTs (reply.draft, pitch.refine) can outlive the shared 10s control-plane
// timeout on their long-latency client.
func (c *domainFactoryClient) salesCall(ctx context.Context, method string, params any, result any) error {
	return c.callWithClient(ctx, method, params, result, salesHTTPClientFor(method))
}

func (c *domainFactoryClient) callWithClient(ctx context.Context, method string, params any, result any, httpClient *http.Client) error {
	if c.cfg == nil || !c.cfg.DomainFactory.Enabled {
		return fmt.Errorf("domain-factory integration is not enabled (add a \"domain-factory\" section to config.json)")
	}
	if httpClient == salesGenerationHTTPClient {
		c.genMu.Lock()
		defer c.genMu.Unlock()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	endpoint := domainFactoryURL(c.cfg)
	if params == nil {
		params = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": time.Now().UnixNano(), "method": method, "params": params,
	})
	if err != nil {
		return fmt.Errorf("encode %s: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key, kerr := config.GetAPIKey("gateway-key"); kerr == nil && key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("post %s to %s: %w", method, endpoint, err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read %s response: %w", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		// The daemon answers JSON-RPC errors with HTTP 200 and the gateway
		// proxy passes them verbatim; any other status is transport-level.
		return fmt.Errorf("domain-factory rpc %s via %s: HTTP %d: %s", method, endpoint, resp.StatusCode, strings.TrimSpace(string(payload)))
	}
	var envelope struct {
		ID     any             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return fmt.Errorf("decode %s: %w", method, err)
	}
	if envelope.Error != nil {
		return &pipelineRPCError{Code: envelope.Error.Code, Message: envelope.Error.Message, method: method}
	}
	if result != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

// leadRow mirrors domain-factory lead.list / lead.get rows (nullable columns
// surface as empty strings).
type leadRow struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	ExternalRef string `json:"external_ref"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	RawHash     string `json:"raw_hash"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// projectRow mirrors domain-factory project.list / project.get rows.
type projectRow struct {
	ID         string `json:"id"`
	LeadID     string `json:"lead_id"`
	Code       string `json:"code"`
	RepoURL    string `json:"repo_url"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
	ArchivedAt string `json:"archived_at,omitempty"`
}

type leadCreateParams struct {
	Source      string            `json:"source"`
	ExternalRef string            `json:"external_ref,omitempty"`
	Title       string            `json:"title,omitempty"`
	Raw         string            `json:"raw,omitempty"`
	Attachments map[string]string `json:"attachments,omitempty"`
}

type leadCreateResult struct {
	ID      string `json:"id"`
	Created bool   `json:"created"`
	Status  string `json:"status"`
}

type projectCreateResult struct {
	ID     string `json:"id"`
	LeadID string `json:"lead_id"`
	Code   string `json:"code"`
	Status string `json:"status"`
}

type projectTransitionParams struct {
	ProjectID string `json:"project_id"`
	ToState   string `json:"to_state"`
	Reason    string `json:"reason,omitempty"`
}

type projectTransitionResult struct {
	ProjectID    string `json:"project_id"`
	ToState      string `json:"to_state"`
	CurrentStage string `json:"current_stage"`
	Status       string `json:"status"`
}

// M3a per-task budget pause: project.resume clears the paused overlay of the
// project's open stage run (overlay only — projects.status is untouched).
type projectResumeParams struct {
	ProjectID string `json:"project_id"`
}

type projectResumeResult struct {
	ProjectID string `json:"project_id"`
	Stage     string `json:"stage"`
	State     string `json:"state"`
}

type approvalRequestParams struct {
	SubjectType string `json:"subject_type"`
	SubjectHash string `json:"subject_hash,omitempty"`
	Action      string `json:"action"`
	// M3a: optional project binding — the daemon validates existence
	// (-32602 on unknown) and stores it on the approvals row.
	ProjectID string `json:"project_id,omitempty"`
}

type approvalRequestResult struct {
	ID int64 `json:"id"`
}

type approvalDecideParams struct {
	ID       int64  `json:"id"`
	Decision string `json:"decision"`
	// M3a quote price capture at G1: optional operator-entered price stored
	// in the approval snapshot (nil = legacy decide without price).
	PriceOverride *string `json:"price_override,omitempty"`
}

type approvalDecideResult struct {
	ID       int64  `json:"id"`
	Decision string `json:"decision"`
}

type reviewSubmitParams struct {
	ProjectID string `json:"project_id"`
	Stage     string `json:"stage"`
	Artifact  string `json:"artifact"`
	Verdict   string `json:"verdict"`
	Reviewer  string `json:"reviewer"`
}

type reviewSubmitResult struct {
	ID                  string `json:"id"`
	ProjectID           string `json:"project_id"`
	ReviewerModelFamily string `json:"reviewer_model_family"`
}

type readinessItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	CheckedAt string `json:"checked_at"`
}

type readinessStatusResult struct {
	Open  bool            `json:"open"`
	Items []readinessItem `json:"items"`
}

type auditEvent struct {
	Seq      int64          `json:"seq"`
	ID       string         `json:"id"`
	Ts       string         `json:"ts"`
	Type     string         `json:"type"`
	Entity   string         `json:"entity"`
	EntityID string         `json:"entity_id"`
	Payload  map[string]any `json:"payload"`
	PrevHash string         `json:"prev_hash"`
}

type auditQueryParams struct {
	Entity   string `json:"entity,omitempty"`
	EntityID string `json:"entity_id,omitempty"`
	AfterSeq int64  `json:"after_seq,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

type auditQueryResult struct {
	Events       []auditEvent `json:"events"`
	Count        int          `json:"count"`
	NextAfterSeq int64        `json:"next_after_seq"`
}

// M1 outbound wire shapes. runRow mirrors domain-factory run.list rows
// (newest first on the wire); outbound.accept returns a free-form acceptance
// record, so it passes through as a generic map. Run dispatch is retired
// (2026-12-29): the cowork ring drives agent-studio members directly.
type runListParams struct {
	ProjectID string `json:"project_id,omitempty"`
}

type runRow struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	Stage       string `json:"stage"`
	Role        string `json:"role"`
	TaskID      string `json:"task_id"`
	Status      string `json:"status"`
	SubagentID  string `json:"subagent_id"`
	Summary     string `json:"summary"`
	ArtifactRef string `json:"artifact_ref"`
	TokensSpent int64  `json:"tokens_spent"`
	Error       string `json:"error"`
	CreatedAt   string `json:"created_at"`
	FinishedAt  string `json:"finished_at"`
}

type runListResult struct {
	Runs  []runRow `json:"runs"`
	Count int      `json:"count"`
}

type outboundSendParams struct {
	ProjectID  string `json:"project_id"`
	Channel    string `json:"channel"`
	PayloadRef string `json:"payload_ref"`
}

type outboundSendResult struct {
	DraftPath   string `json:"draft_path"`
	PackageHash string `json:"package_hash"`
	Sent        bool   `json:"sent"`
}

// M2 task 4: outbound.transmit result — sent=false with draft_mode=true is
// the normal sidecar-unavailable fallback, never an error.
type outboundTransmitResult struct {
	DeliveryID string `json:"delivery_id"`
	MessageID  string `json:"message_id"`
	Sent       bool   `json:"sent"`
	DraftMode  bool   `json:"draft_mode"`
}

// outboundListRow mirrors one domain-factory outbound.list delivery row (newest
// first on the wire). approved is the G5a binding against the CURRENT
// on-disk delivery-package.md hash — the same binding transmit re-checks.
type outboundListRow struct {
	DeliveryID  string `json:"delivery_id"`
	ProjectID   string `json:"project_id"`
	PackageHash string `json:"package_hash"`
	Channel     string `json:"channel"`
	Accepted    bool   `json:"accepted"`
	Sent        bool   `json:"sent"`
	Approved    bool   `json:"approved"`
}

type outboundListResult struct {
	Deliveries []outboundListRow `json:"deliveries"`
	Count      int               `json:"count"`
}

// M2 task 10: weekly commercial report wire shapes. reportListRow mirrors
// one domain-factory report.list row (sent_at empty until the self-send actually
// completed); reportGet returns the stored markdown back.
type reportListRow struct {
	ID          string `json:"id"`
	GeneratedAt string `json:"generated_at"`
	SentAt      string `json:"sent_at"`
}

type reportListResult struct {
	Reports []reportListRow `json:"reports"`
	Count   int             `json:"count"`
}

type reportGetResult struct {
	ID          string `json:"id"`
	GeneratedAt string `json:"generated_at"`
	SentAt      string `json:"sent_at"`
	Markdown    string `json:"markdown"`
}

// M3a task 6: retro.get wire shapes. retroSpend mirrors the per-project
// token actual (costs table sums); retroRow mirrors the domain-factory retro.get
// retro object. Missing-data sentinels: QuotePrice "" = no approved price
// recorded, ActualCost 0 = no money actual recorded, VariancePct nil = not
// computable, zero token actuals = token data missing upstream (#826) —
// the console panel renders each as an explicit missing line, never "0".
type retroSpend struct {
	TokensIn  int64 `json:"tokens_in"`
	TokensOut int64 `json:"tokens_out"`
}

type retroRow struct {
	ProjectID   string     `json:"project_id"`
	Code        string     `json:"code"`
	Title       string     `json:"title"`
	QuotePrice  string     `json:"quote_price"`
	ActualCost  float64    `json:"actual_cost"`
	ActualSpend retroSpend `json:"actual_spend"`
	VariancePct *float64   `json:"variance_pct"`
	GeneratedAt string     `json:"generated_at"`
}

type retroGetResult struct {
	Retro *retroRow `json:"retro"`
}

func (c *domainFactoryClient) runList(projectID string) (runListResult, error) {
	var res runListResult
	err := c.call("run.list", runListParams{ProjectID: projectID}, &res)
	return res, err
}

func (c *domainFactoryClient) outboundSend(projectID, channel, payloadRef string) (outboundSendResult, error) {
	var res outboundSendResult
	err := c.call("outbound.send", outboundSendParams{
		ProjectID: projectID, Channel: channel, PayloadRef: payloadRef,
	}, &res)
	return res, err
}

func (c *domainFactoryClient) outboundAccept(projectID string) (map[string]any, error) {
	res := map[string]any{}
	err := c.call("outbound.accept", map[string]any{"project_id": projectID}, &res)
	return res, err
}

func (c *domainFactoryClient) outboundTransmit(projectID string) (outboundTransmitResult, error) {
	var res outboundTransmitResult
	err := c.call("outbound.transmit", map[string]any{"project_id": projectID}, &res)
	return res, err
}

func (c *domainFactoryClient) outboundList(projectID string) (outboundListResult, error) {
	var res outboundListResult
	err := c.call("outbound.list", map[string]any{"project_id": projectID}, &res)
	return res, err
}

func (c *domainFactoryClient) reportList() (reportListResult, error) {
	var res reportListResult
	err := c.call("report.list", nil, &res)
	return res, err
}

func (c *domainFactoryClient) reportGet(id string) (reportGetResult, error) {
	var res reportGetResult
	err := c.call("report.get", map[string]any{"id": id}, &res)
	return res, err
}

func (c *domainFactoryClient) retroGet(projectID string) (retroGetResult, error) {
	var res retroGetResult
	err := c.call("retro.get", map[string]any{"project_id": projectID}, &res)
	return res, err
}

type projectCostSummary struct {
	TokensIn  int64
	TokensOut int64
	ModelCost float64
	Recorded  bool
}

func (c *domainFactoryClient) costsReport() (map[string]projectCostSummary, error) {
	var raw struct {
		Rows json.RawMessage `json:"rows"`
	}
	if err := c.call("costs.report", map[string]any{}, &raw); err != nil {
		return nil, err
	}
	if len(raw.Rows) == 0 || string(raw.Rows) == "null" {
		return nil, fmt.Errorf("costs.report response has no rows array")
	}
	var rows []struct {
		ProjectID string  `json:"project_id"`
		TokensIn  int64   `json:"tokens_in"`
		TokensOut int64   `json:"tokens_out"`
		ModelCost float64 `json:"est_cost"`
	}
	if err := json.Unmarshal(raw.Rows, &rows); err != nil {
		return nil, fmt.Errorf("costs.report rows: %w", err)
	}
	out := make(map[string]projectCostSummary)
	for _, row := range rows {
		if row.ProjectID == "" {
			return nil, fmt.Errorf("costs.report row has empty project_id")
		}
		summary := out[row.ProjectID]
		summary.TokensIn += row.TokensIn
		summary.TokensOut += row.TokensOut
		summary.ModelCost += row.ModelCost
		summary.Recorded = true
		out[row.ProjectID] = summary
	}
	return out, nil
}

// M4 source browse wire shapes. source.browse lists one configured source's
// rows: kind=email items are mailbox messages ({uid, message_id, subject,
// from_addr, date, excerpt, ingested, lead_id?}); every other kind returns
// queue rows ({lead_id, title, status, received_at}) plus note "queue rows".
// Items differ per kind, so they ride through as raw JSON — the console
// proxies them verbatim to the browser. source.ingest promotes one mailbox
// message into a lead.
type sourceBrowseParams struct {
	Source string `json:"source"`
	Limit  int    `json:"limit"`
}

type sourceBrowseResult struct {
	Source string          `json:"source"`
	Kind   string          `json:"kind"`
	Items  json.RawMessage `json:"items"`
	Note   string          `json:"note,omitempty"`
}

type sourceIngestParams struct {
	Source string `json:"source"`
	UID    int64  `json:"uid"`
}

type sourceIngestResult struct {
	LeadID  string `json:"lead_id"`
	Created bool   `json:"created"`
}

func (c *domainFactoryClient) sourceBrowse(source string, limit int) (sourceBrowseResult, error) {
	var res sourceBrowseResult
	err := c.call("source.browse", sourceBrowseParams{Source: source, Limit: limit}, &res)
	return res, err
}

func (c *domainFactoryClient) sourceIngest(source string, uid int64) (sourceIngestResult, error) {
	var res sourceIngestResult
	err := c.call("source.ingest", sourceIngestParams{Source: source, UID: uid}, &res)
	return res, err
}

// sourceFeedback records one operator markup decision (M4b): accept/reject
// on a browsed message, with the snapshot the induction learns from.
type sourceFeedbackParams struct {
	Source      string                 `json:"source"`
	ExternalRef string                 `json:"external_ref"`
	Decision    string                 `json:"decision"`
	Snapshot    sourceFeedbackSnapshot `json:"snapshot"`
	Ingest      bool                   `json:"ingest"`
}

type sourceFeedbackSnapshot struct {
	Subject  string `json:"subject"`
	FromAddr string `json:"from_addr"`
	Excerpt  string `json:"excerpt"`
}

type sourceFeedbackResult struct {
	FeedbackID int64  `json:"feedback_id"`
	LeadID     string `json:"lead_id,omitempty"`
	Created    bool   `json:"created"`
}

func (c *domainFactoryClient) sourceFeedback(source, externalRef, decision string, snap sourceFeedbackSnapshot, ingest bool) (sourceFeedbackResult, error) {
	var res sourceFeedbackResult
	err := c.call("source.feedback", sourceFeedbackParams{
		Source: source, ExternalRef: externalRef, Decision: decision,
		Snapshot: snap, Ingest: ingest,
	}, &res)
	return res, err
}

// sourceRulesPropose reads the induced rule proposal for one source (read
// leg). Rules ride as raw JSON (the shape is the browser's to render).
type sourceRulesProposeResult struct {
	Source  string          `json:"source"`
	Rules   json.RawMessage `json:"rules"`
	BasedOn json.RawMessage `json:"based_on"`
}

func (c *domainFactoryClient) sourceRulesPropose(source string) (sourceRulesProposeResult, error) {
	var res sourceRulesProposeResult
	err := c.call("source.rules.propose", map[string]any{"source": source}, &res)
	return res, err
}

// sourceRulesApply writes operator-approved rules back to the source yaml.
type sourceRulesApplyParams struct {
	Source string `json:"source"`
	Rules  []struct {
		Field   string `json:"field"`
		Matches string `json:"matches"`
	} `json:"rules"`
}

type sourceRulesApplyResult struct {
	Applied int `json:"applied"`
}

func (c *domainFactoryClient) sourceRulesApply(source string, rules []struct {
	Field   string `json:"field"`
	Matches string `json:"matches"`
}) (sourceRulesApplyResult, error) {
	var res sourceRulesApplyResult
	err := c.call("source.rules.apply", sourceRulesApplyParams{Source: source, Rules: rules}, &res)
	return res, err
}

// outboundConfigGet reads the outbound.yaml editor payload (read leg).
type outboundConfigResult struct {
	SMTPHost   string               `json:"smtp_host"`
	SMTPPort   int                  `json:"smtp_port"`
	From       string               `json:"from"`
	Username   string               `json:"username"`
	Credential string               `json:"credential"`
	Transmit   outboundTransmitWire `json:"transmit"`
	Report     outboundReportWire   `json:"report"`
}

type outboundTransmitWire struct {
	Enabled    bool   `json:"enabled"`
	Credential string `json:"credential"`
}

type outboundReportWire struct {
	To         string `json:"to"`
	Credential string `json:"credential"`
	Interval   string `json:"interval"`
}

func (c *domainFactoryClient) outboundConfigGet() (outboundConfigResult, error) {
	var res outboundConfigResult
	err := c.call("outbound.config.get", nil, &res)
	return res, err
}

// outboundConfigUpdate posts the edited fields (validated server-side by
// the daemon; a daemon validation error is a 502 fail-visible).
func (c *domainFactoryClient) outboundConfigUpdate(p outboundConfigResult) (outboundConfigResult, error) {
	var res outboundConfigResult
	err := c.call("outbound.config.update", p, &res)
	return res, err
}

// configGet returns the daemon's whole config (PascalCase keys — the
// domain-factory config struct has no json tags on the wire).
func (c *domainFactoryClient) configGet() (map[string]any, error) {
	res := map[string]any{}
	if err := c.call("config.get", nil, &res); err != nil {
		return nil, err
	}
	return res, nil
}

func (c *domainFactoryClient) readinessStatus() (readinessStatusResult, error) {
	var res readinessStatusResult
	err := c.call("readiness.status", nil, &res)
	return res, err
}

func (c *domainFactoryClient) leadList() ([]leadRow, error) {
	var res []leadRow
	err := c.call("lead.list", nil, &res)
	return res, err
}

// leadRawResult mirrors the domain-factory lead.raw result: the verbatim
// intake payload of one lead with its hash and tree-relative path.
type leadRawResult struct {
	ID        string `json:"id"`
	RawSHA256 string `json:"raw_sha256"`
	RawPath   string `json:"raw_path"`
	Raw       string `json:"raw"`
}

func (c *domainFactoryClient) leadRaw(id string) (leadRawResult, error) {
	var res leadRawResult
	err := c.call("lead.raw", map[string]any{"id": id}, &res)
	return res, err
}

// leadExportRow mirrors the domain-factory lead.export row: one lead with its
// already-mapped evidence record (nil record = no exportable mapping).
type leadExportRow struct {
	ID          string         `json:"id"`
	Source      string         `json:"source"`
	ExternalRef string         `json:"external_ref"`
	Title       string         `json:"title"`
	Status      string         `json:"status"`
	RawSHA256   string         `json:"raw_sha256"`
	CollectedAt string         `json:"collected_at"`
	CanonicalID string         `json:"canonical_id"`
	Record      map[string]any `json:"record"`
	// Migrated pipeline state (ea5fc7d): the daemon annotates every row
	// with the lead's stage state from the lead_stage_state table.
	Stage        string `json:"stage,omitempty"`
	AnalysisJSON string `json:"analysis_json,omitempty"`
	QuoteJSON    string `json:"quote_json,omitempty"`
	RejectJSON   string `json:"reject_json,omitempty"`
}

// leadExportResult mirrors the domain-factory lead.export result: the mapped
// rows already narrowed by the daemon-side operator budget filter, plus the
// count of rows the filter hid (surfaced as hidden_by_filter, 2026-12-28
// incident: a filtered view must never read as the full pipeline).
type leadExportResult struct {
	Rows        []leadExportRow `json:"rows"`
	HiddenCount int             `json:"hidden_count"`
}

func (c *domainFactoryClient) leadExport() (leadExportResult, error) {
	c.cacheMu.Lock()
	ttl := c.exportTTL
	if ttl <= 0 {
		ttl = domainFactoryReadCacheTTL
	}
	if c.exportCached {
		if time.Since(c.exportAt) < ttl {
			res := c.exportCache
			c.cacheMu.Unlock()
			return res, nil
		}
		// Stale-while-revalidate: an expired snapshot still answers instantly
		// (the cold export costs ~0.3s over the gateway and ships ~2.3MB);
		// one background goroutine refreshes it for the next caller.
		res := c.exportCache
		if !c.exportRefreshing {
			c.exportRefreshing = true
			go c.refreshLeadExport()
		}
		c.cacheMu.Unlock()
		return res, nil
	}
	c.cacheMu.Unlock()
	return c.fetchLeadExport()
}

func (c *domainFactoryClient) fetchLeadExport() (leadExportResult, error) {
	var res leadExportResult
	if err := c.call("lead.export", nil, &res); err != nil {
		c.cacheMu.Lock()
		c.exportRefreshing = false
		c.cacheMu.Unlock()
		return res, err
	}
	c.cacheMu.Lock()
	c.exportCache = res
	c.exportAt = time.Now()
	c.exportCached = true
	c.exportRefreshing = false
	c.cacheMu.Unlock()
	return res, nil
}

func (c *domainFactoryClient) refreshLeadExport() {
	_, _ = c.fetchLeadExport()
}

func (c *domainFactoryClient) projectList() ([]projectRow, error) {
	c.cacheMu.Lock()
	ttl := c.projectsTTL
	if ttl <= 0 {
		ttl = domainFactoryReadCacheTTL
	}
	if c.projectsCached && time.Since(c.projectsAt) < ttl {
		res := c.projectsCache
		c.cacheMu.Unlock()
		return res, nil
	}
	c.cacheMu.Unlock()

	var res []projectRow
	if err := c.call("project.list", nil, &res); err != nil {
		return res, err
	}
	c.cacheMu.Lock()
	c.projectsCache = res
	c.projectsAt = time.Now()
	c.projectsCached = true
	c.cacheMu.Unlock()
	return res, nil
}

func (c *domainFactoryClient) leadCreate(source, externalRef, title, raw string, attachments map[string]string) (leadCreateResult, error) {
	var res leadCreateResult
	err := c.call("lead.create", leadCreateParams{
		Source: source, ExternalRef: externalRef, Title: title, Raw: raw, Attachments: attachments,
	}, &res)
	return res, err
}

func (c *domainFactoryClient) projectCreate(leadID string) (projectCreateResult, error) {
	var res projectCreateResult
	err := c.call("project.create", map[string]any{"lead_id": leadID}, &res)
	return res, err
}

func (c *domainFactoryClient) projectTransition(projectID, toState, reason string) (projectTransitionResult, error) {
	var res projectTransitionResult
	err := c.call("project.transition", projectTransitionParams{
		ProjectID: projectID, ToState: toState, Reason: reason,
	}, &res)
	return res, err
}

func (c *domainFactoryClient) projectResume(projectID string) (projectResumeResult, error) {
	var res projectResumeResult
	err := c.call("project.resume", projectResumeParams{ProjectID: projectID}, &res)
	return res, err
}

func (c *domainFactoryClient) approvalRequest(subjectType, subjectHash, action, projectID string) (int64, error) {
	var res approvalRequestResult
	err := c.call("approval.request", approvalRequestParams{
		SubjectType: subjectType, SubjectHash: subjectHash, Action: action, ProjectID: projectID,
	}, &res)
	return res.ID, err
}

func (c *domainFactoryClient) approvalDecide(id int64, decision string, priceOverride *string) (approvalDecideResult, error) {
	var res approvalDecideResult
	err := c.call("approval.decide", approvalDecideParams{ID: id, Decision: decision, PriceOverride: priceOverride}, &res)
	return res, err
}

// filterGet / filterSet proxy the operator budget filter that lives in the
// domain-factory lead store (2026-12-28 boundary ruling: the rule belongs with
// the ledger; the console is a thin GUI proxy).
type filterGetResult struct {
	MinBudgetMax *float64 `json:"min_budget_max"`
}

func (c *domainFactoryClient) filterGet() (filterGetResult, error) {
	var res filterGetResult
	err := c.call("filter.get", nil, &res)
	return res, err
}

func (c *domainFactoryClient) filterSet(minBudgetMax *float64) (filterGetResult, error) {
	params := map[string]any{"min_budget_max": minBudgetMax}
	var res filterGetResult
	err := c.call("filter.set", params, &res)
	return res, err
}

// stagePut upserts one lead's pipeline stage state in the domain-factory store
// (2026-12-29 boundary ruling: stage state is a business fact and lives
// with the ledger; the console no longer keeps stage files as truth).
func (c *domainFactoryClient) stagePut(canonicalID, stage string, analysis, quote, reject json.RawMessage) error {
	params := map[string]any{"canonical_id": canonicalID, "stage": stage}
	if len(analysis) > 0 {
		params["analysis"] = analysis
	}
	if len(quote) > 0 {
		params["quote"] = quote
	}
	if len(reject) > 0 {
		params["reject"] = reject
	}
	return c.call("stage.put", params, nil)
}

// leadAnalyzeResult mirrors the domain-factory lead.analyze result: the
// daemon scores the raw intake, drafts the quote, and owns the
// quote_drafted transition. The console consumes the verdict only.
type leadAnalyzeResult struct {
	CanonicalID    string `json:"canonical_id"`
	Stage          string `json:"stage"`
	Source         string `json:"source"`
	FitScore       int    `json:"fit_score"`
	FitTier        string `json:"fit_tier"`
	Recommendation string `json:"recommendation"`
}

// leadAnalyze runs the analyst leg for one lead on the daemon. A successful
// call invalidates the lead-export cache so the next projection read sees
// the fresh stage state instead of serving a stale snapshot.
func (c *domainFactoryClient) leadAnalyze(canonicalID string) (leadAnalyzeResult, error) {
	var res leadAnalyzeResult
	err := c.call("lead.analyze", map[string]any{"canonical_id": canonicalID}, &res)
	if err == nil {
		c.invalidateLeadExport()
	}
	return res, err
}

// invalidateLeadExport drops the cached lead.export snapshot so mutation
// paths never leave a stale projection behind.
func (c *domainFactoryClient) invalidateLeadExport() {
	c.cacheMu.Lock()
	c.exportCached = false
	c.cacheMu.Unlock()
}

// stageGetResult mirrors the domain-factory stage.get result (leadStageState).
type stageGetResult struct {
	CanonicalID  string `json:"canonical_id"`
	Stage        string `json:"stage"`
	AnalysisJSON string `json:"analysis_json"`
	QuoteJSON    string `json:"quote_json"`
	RejectJSON   string `json:"reject_json"`
}

func (c *domainFactoryClient) stageGet(canonicalID string) (stageGetResult, error) {
	var res stageGetResult
	err := c.call("stage.get", map[string]any{"canonical_id": canonicalID}, &res)
	return res, err
}

func (c *domainFactoryClient) reviewSubmit(projectID, stage, artifact, verdict, reviewer string) (reviewSubmitResult, error) {
	var res reviewSubmitResult
	err := c.call("review.submit", reviewSubmitParams{
		ProjectID: projectID, Stage: stage, Artifact: artifact, Verdict: verdict, Reviewer: reviewer,
	}, &res)
	return res, err
}

func (c *domainFactoryClient) auditQuery(entity, entityID string, afterSeq int64, limit int) (auditQueryResult, error) {
	var res auditQueryResult
	err := c.call("audit.query", auditQueryParams{
		Entity: entity, EntityID: entityID, AfterSeq: afterSeq, Limit: limit,
	}, &res)
	return res, err
}

// warmReadCaches prefetches the heavy read snapshots so the first Business
// page load hits a warm cache instead of paying the cold export round trip.
// Intended for a background goroutine at server start; errors are ignored
// (the cache stays cold and the next read fails visible as before).
func (c *domainFactoryClient) warmReadCaches() {
	_, _ = c.fetchLeadExport()
	_, _ = c.projectList()
}
