// Package freelancerapi is the single outbound Freelancer HTTP adapter for
// the business pipeline. All writes (bid submit, employer message) fire only
// on explicit human action from the console routes; read paths (bid status)
// are the only calls the server may make on its own.
package freelancerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client calls the Freelancer public API with an OAuth bearer token.
// Token resolution happens once at call sites; the token must never be
// logged or embedded in returned errors.
type Client struct {
	HTTP    *http.Client
	BaseURL string
	Token   string
	Log     *log.Logger

	selfMu     sync.Mutex
	selfID     int64
	selfLoaded bool
}

// BidRequest is one bid submission payload.
type BidRequest struct {
	ProjectID           int64
	Amount              float64
	PeriodDays          int
	MilestonePercentage int
	Description         string
}

// Job is one Freelancer skill (the API calls profile and project skills
// "jobs"). It appears both on the bidder profile and on the project's
// required-skill list.
type Job struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// BidReceipt is the persisted evidence of a bid write or status read.
type BidReceipt struct {
	BidID     int64           `json:"bid_id"`
	ProjectID int64           `json:"project_id,omitempty"`
	BidderID  int64           `json:"bidder_id,omitempty"`
	Status    string          `json:"status"`
	Raw       json.RawMessage `json:"raw"`
}

// MessageReceipt is the persisted evidence of an employer message send.
type MessageReceipt struct {
	MessageID int64           `json:"message_id"`
	Raw       json.RawMessage `json:"raw"`
}

// keychainRunner reads a secret from the OS keychain; injectable for tests.
type keychainRunner func(service, account string) (string, error)

// ResolveToken resolves the Freelancer OAuth token: env
// FREELANCER_OAUTH_TOKEN first, then the macOS keychain entry
// "freelancer" / "oauth". Empty string on failure — callers must fail visible.
func ResolveToken(runner keychainRunner) string {
	if tok := strings.TrimSpace(os.Getenv("FREELANCER_OAUTH_TOKEN")); tok != "" {
		return tok
	}
	if runner == nil {
		runner = defaultKeychainRead
	}
	tok, err := runner("freelancer", "oauth")
	if err != nil {
		log.Printf("freelancerapi: keychain token unavailable: %v", err)
		return ""
	}
	return strings.TrimSpace(tok)
}

func defaultKeychainRead(service, account string) (string, error) {
	cmd := exec.Command("security", "find-generic-password", "-s", service, "-a", account, "-w")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func newDefaultHTTP() *http.Client {
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return newDefaultHTTP()
}

func (c *Client) logger() *log.Logger {
	if c.Log != nil {
		return c.Log
	}
	return log.Default()
}

// do executes one authenticated request and decodes the standard
// {"result": ...} envelope. Errors carry the status code and a truncated
// body, never the token.
func (c *Client) do(ctx context.Context, method, path string, form url.Values, out any) error {
	if strings.TrimSpace(c.Token) == "" {
		return errors.New("freelancer api token not configured")
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("freelancer api unreachable: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("freelancer api read failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet := string(data)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		// An error page can echo the Authorization header; scrub the token
		// before the snippet reaches logs, events.jsonl, or the 502 body.
		if c.Token != "" {
			snippet = strings.ReplaceAll(snippet, c.Token, "[redacted]")
		}
		return fmt.Errorf("freelancer api %s: %d %s", path, resp.StatusCode, snippet)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("freelancer api bad envelope: %w", err)
	}
	// Some endpoints (profile job mutations) return {"status":"success"}
	// with no result member; an absent result is not an error.
	if out != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return fmt.Errorf("freelancer api bad result: %w", err)
		}
	}
	c.logger().Printf("freelancerapi: %s %s ok", method, path)
	return nil
}

// doJSON sends a JSON request body and parses the standard result envelope.
func (c *Client) doJSON(ctx context.Context, method, path string, body []byte, out any) error {
	if strings.TrimSpace(c.Token) == "" {
		return errors.New("freelancer api token not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("freelancer api unreachable: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("freelancer api read failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet := string(data)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		if c.Token != "" {
			snippet = strings.ReplaceAll(snippet, c.Token, "[redacted]")
		}
		return fmt.Errorf("freelancer api %s: %d %s", path, resp.StatusCode, snippet)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("freelancer api bad envelope: %w", err)
	}
	// Some endpoints (profile job mutations) return {"status":"success"}
	// with no result member; an absent result is not an error.
	if out != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return fmt.Errorf("freelancer api bad result: %w", err)
		}
	}
	c.logger().Printf("freelancerapi: %s %s ok", method, path)
	return nil
}

// SubmitBid places one bid. Writes are not retried: a retry could double-bid.
// Self returns the authenticated user id (GET /api/users/0.1/self/), cached
// on the client: every bid submission needs it as bidder_id.
func (c *Client) Self(ctx context.Context) (int64, error) {
	c.selfMu.Lock()
	defer c.selfMu.Unlock()
	if c.selfLoaded {
		return c.selfID, nil
	}
	var result struct {
		ID int64 `json:"id"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/users/0.1/self/", nil, &result); err != nil {
		return 0, err
	}
	if result.ID <= 0 {
		return 0, fmt.Errorf("self: invalid user id %d", result.ID)
	}
	c.selfID = result.ID
	c.selfLoaded = true
	return c.selfID, nil
}

// SubmitBid places a bid per the official docs (usecasesBidOnProject): a JSON
// body of project_id/bidder_id/amount/period[/description] posted to the bids
// collection. The earlier form-encoded bid_amount variant is rejected 405.
func (c *Client) SubmitBid(ctx context.Context, req BidRequest) (BidReceipt, error) {
	bidderID, err := c.Self(ctx)
	if err != nil {
		return BidReceipt{}, fmt.Errorf("resolve bidder id: %w", err)
	}
	payload := map[string]any{
		"project_id":           req.ProjectID,
		"bidder_id":            bidderID,
		"amount":               req.Amount,
		"period":               req.PeriodDays,
		"milestone_percentage": req.MilestonePercentage,
	}
	if strings.TrimSpace(req.Description) != "" {
		payload["description"] = req.Description
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return BidReceipt{}, err
	}
	var result struct {
		ID        int64  `json:"id"`
		ProjectID int64  `json:"project_id"`
		BidderID  int64  `json:"bidder_id"`
		Status    string `json:"status"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/projects/0.1/bids/", body, &result); err != nil {
		return BidReceipt{}, err
	}
	if result.ID <= 0 {
		return BidReceipt{}, fmt.Errorf("bid submit returned missing or nonpositive bid id %d", result.ID)
	}
	return BidReceipt{BidID: result.ID, ProjectID: result.ProjectID, BidderID: result.BidderID, Status: result.Status, Raw: mustJSON(result)}, nil
}

// ProjectJobs lists the skills a project requires. job_details=true is
// mandatory: without it the API returns an empty jobs array and a skill
// pre-check would silently pass on a project that requires skills.
func (c *Client) ProjectJobs(ctx context.Context, projectID int64) ([]Job, error) {
	path := "/api/projects/0.1/projects/" + strconv.FormatInt(projectID, 10) +
		"/?jobs=true&job_details=true"
	var result struct {
		Jobs []Job `json:"jobs"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &result); err != nil {
		return nil, err
	}
	return result.Jobs, nil
}

// ProfileJobs lists the skills on the authenticated user's profile.
func (c *Client) ProfileJobs(ctx context.Context) ([]Job, error) {
	var result struct {
		Jobs []Job `json:"jobs"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/users/0.1/self/?jobs=true", nil, &result); err != nil {
		return nil, err
	}
	return result.Jobs, nil
}

// CheckBidSkills blocks a bid before any write when the profile lacks skills
// the project requires. A project with an empty skill list passes. A read
// failure degrades open (nil): the pre-check only blocks on a proven gap, and
// a real upstream outage surfaces on the bid write itself. The error names
// every missing skill so the operator can fix the profile in one pass.
func (c *Client) CheckBidSkills(ctx context.Context, projectID int64) error {
	missing, err := c.MissingBidSkills(ctx, projectID)
	if err != nil {
		c.logger().Printf("freelancerapi: skill pre-check skipped: %v", err)
		return nil
	}
	if len(missing) > 0 {
		names := make([]string, len(missing))
		for i, j := range missing {
			names[i] = j.Name
		}
		return fmt.Errorf("profile missing required skills: %s (add them on Freelancer before bidding)", strings.Join(names, ", "))
	}
	return nil
}

// MissingBidSkills returns the project-required jobs the freelancer profile
// does not have. Read failures surface as errors; the caller decides whether
// to degrade open.
func (c *Client) MissingBidSkills(ctx context.Context, projectID int64) ([]Job, error) {
	required, err := c.ProjectJobs(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if len(required) == 0 {
		return nil, nil
	}
	owned, err := c.ProfileJobs(ctx)
	if err != nil {
		return nil, err
	}
	ownedIDs := make(map[int64]bool, len(owned))
	for _, j := range owned {
		ownedIDs[j.ID] = true
	}
	var missing []Job
	for _, j := range required {
		if !ownedIDs[j.ID] {
			missing = append(missing, j)
		}
	}
	return missing, nil
}

// UpdateProfileSkills mutates the freelancer profile: removes first (query
// params — a form or JSON body silently fails on DELETE), then adds (JSON
// body). A failed remove aborts before the add: swapping on a half-removed
// profile could push the count over the platform cap.
func (c *Client) UpdateProfileSkills(ctx context.Context, add, remove []int64) error {
	if len(remove) > 0 {
		q := url.Values{}
		for _, id := range remove {
			q.Add("jobs[]", strconv.FormatInt(id, 10))
		}
		var out map[string]any
		if err := c.do(ctx, http.MethodDelete, "/api/users/0.1/self/jobs/?"+q.Encode(), nil, &out); err != nil {
			return fmt.Errorf("remove profile skills %v: %w", remove, err)
		}
	}
	if len(add) > 0 {
		body, _ := json.Marshal(map[string]any{"jobs[]": add})
		var out map[string]any
		if err := c.doJSON(ctx, http.MethodPost, "/api/users/0.1/self/jobs/", body, &out); err != nil {
			return fmt.Errorf("add profile skills %v: %w", add, err)
		}
	}
	return nil
}

// bidSkillEvictionOrder lists profile skills allowed to be auto-dropped,
// weakest-first: niche marketing/design/finance categories that rarely
// appear on the leads this console bids on. Anything not listed here is
// protected (AI/dev/data/writing/CAD core). Order decides eviction.
var bidSkillEvictionOrder = []int64{
	22,  // Translation
	53,  // Accounting
	52,  // Video Services
	32,  // Logo Design
	57,  // Photoshop
	20,  // Graphic Design
	24,  // Legal
	64,  // Sales
	179, // Finance
	129, // Virtual Assistant
	569, // Email Marketing
	25,  // Internet Marketing
	82,  // Marketing
	37,  // Project Management
}

// bidSkillDropNameHints are lowercase substrings of niche skill names that
// are safe to drop when the platform cap blocks an add. Core engineering
// skills (languages, frameworks, databases, devops) deliberately do not
// match, so a swap can never evict the profile's competitive core.
var bidSkillDropNameHints = []string{
	"translat", "account", "bookkeep", "market", "seo", "design", "logo",
	"photoshop", "illustrat", "video", "audio", "voice", "legal", "sales",
	"financ", "assistant", "data entry", "typing", "research", "writing",
	"editing", "proofread",
}

func bidSkillNameDroppable(name string) bool {
	lower := strings.ToLower(name)
	for _, hint := range bidSkillDropNameHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

// SwapBidSkills adds the missing project skills to the profile. Eviction is
// a fallback only: the add runs first, and skills are dropped solely when
// the platform rejects the add (cap or similar). Eviction candidates come
// from the fixed niche-id order first, then from any owned skill whose name
// matches a niche hint — never skills the project requires and never
// non-matching (core) names. Returns the ids actually removed and added;
// fails with the upstream add error included when even eviction cannot free
// enough slots.
func (c *Client) SwapBidSkills(ctx context.Context, missing []Job, profile []Job) (added, removed []int64, err error) {
	requiredIDs := make(map[int64]bool, len(missing))
	for _, j := range missing {
		requiredIDs[j.ID] = true
	}
	owned := make(map[int64]bool, len(profile))
	for _, j := range profile {
		owned[j.ID] = true
	}
	for _, j := range missing {
		if !owned[j.ID] {
			added = append(added, j.ID)
		}
	}
	if len(added) == 0 {
		return nil, nil, nil
	}
	addErr := c.UpdateProfileSkills(ctx, added, nil)
	if addErr == nil {
		return added, nil, nil
	}
	// Add rejected: free slots. Whitelist ids first (fixed niche order),
	// then any other owned niche-named skill; never required skills.
	removedIDs := make(map[int64]bool)
	for _, id := range bidSkillEvictionOrder {
		if len(removed) >= len(added) {
			break
		}
		if owned[id] && !requiredIDs[id] {
			removed = append(removed, id)
			removedIDs[id] = true
		}
	}
	for _, j := range profile {
		if len(removed) >= len(added) {
			break
		}
		if requiredIDs[j.ID] || removedIDs[j.ID] {
			continue
		}
		if bidSkillNameDroppable(j.Name) {
			removed = append(removed, j.ID)
			removedIDs[j.ID] = true
		}
	}
	if len(removed) < len(added) {
		return nil, nil, fmt.Errorf("profile skill add failed (%v) and only %d of %d needed skills could be freed from the profile; fix on Freelancer before bidding", addErr, len(removed), len(added))
	}
	removed = removed[:len(added)]
	if err := c.UpdateProfileSkills(ctx, added, removed); err != nil {
		return nil, nil, err
	}
	return added, removed, nil
}

// BidStatus reads the current status of one submitted bid.
func (c *Client) BidStatus(ctx context.Context, bidID int64) (BidReceipt, error) {
	path := "/api/projects/0.1/bids/" + strconv.FormatInt(bidID, 10) + "/"
	var result struct {
		ID        int64  `json:"id"`
		ProjectID int64  `json:"project_id"`
		BidderID  int64  `json:"bidder_id"`
		Status    string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &result); err != nil {
		return BidReceipt{}, err
	}
	if result.ID <= 0 || result.ID != bidID {
		return BidReceipt{}, fmt.Errorf("bid status returned invalid id %d, want %d", result.ID, bidID)
	}
	return BidReceipt{BidID: result.ID, ProjectID: result.ProjectID, BidderID: result.BidderID, Status: result.Status, Raw: mustJSON(result)}, nil
}

// SendMessage posts one message onto an awarded project thread.
func (c *Client) SendMessage(ctx context.Context, projectID int64, body string) (MessageReceipt, error) {
	form := url.Values{
		"project_id": {strconv.FormatInt(projectID, 10)},
		"body":       {body},
	}
	var result struct {
		ID int64 `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/projects/0.1/messages/", form, &result); err != nil {
		return MessageReceipt{}, err
	}
	return MessageReceipt{MessageID: result.ID, Raw: mustJSON(result)}, nil
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return bytes.TrimSpace(data)
}
