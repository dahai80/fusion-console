package freelancerapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestSubmitBidSendsJSONPerDocsAndParsesReceipt(t *testing.T) {
	var gotPath string
	var gotAuth string
	var gotContentType string
	var gotSelfCalls int
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/users/0.1/self/" {
			gotSelfCalls++
			w.Write([]byte(`{"status":"success","result":{"id":25832130,"username":"bidder"}}`))
			return
		}
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("request body not json: %v (%s)", err, body)
		}
		w.Write([]byte(`{"status":"success","result":{"id":777,"status":"active"}}`))
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	rc, err := c.SubmitBid(context.Background(), BidRequest{ProjectID: 40877696, Amount: 1000, PeriodDays: 3, MilestonePercentage: 50, Description: "pitch"})
	if err != nil {
		t.Fatalf("SubmitBid: %v", err)
	}
	if gotSelfCalls != 1 {
		t.Errorf("self resolved %d times, want 1 (bidder_id source)", gotSelfCalls)
	}
	if gotPath != "/api/projects/0.1/bids/" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer tok-123" {
		t.Errorf("auth = %q", gotAuth)
	}
	if !strings.Contains(gotContentType, "application/json") {
		t.Errorf("content-type = %q, want application/json per docs", gotContentType)
	}
	if gotBody["project_id"] != float64(40877696) || gotBody["amount"] != float64(1000) ||
		gotBody["bidder_id"] != float64(25832130) || gotBody["period"] != float64(3) ||
		gotBody["milestone_percentage"] != float64(50) ||
		gotBody["description"] != "pitch" {
		t.Errorf("json body mismatch: %v", gotBody)
	}
	if rc.BidID != 777 || rc.Status != "active" {
		t.Errorf("receipt = %+v", rc)
	}
	var raw map[string]any
	if err := json.Unmarshal(rc.Raw, &raw); err != nil {
		t.Errorf("raw receipt not json: %v", err)
	}
}

func TestSubmitBidRejectsMissingOrNonPositiveBidID(t *testing.T) {
	for _, body := range []string{`{"result":{}}`, `{"result":{"id":0}}`, `{"result":{"id":-1}}`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/users/0.1/self/" {
					w.Write([]byte(`{"result":{"id":7}}`))
					return
				}
				w.Write([]byte(body))
			}))
			defer srv.Close()
			client := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "test-token"}
			receipt, err := client.SubmitBid(context.Background(), BidRequest{ProjectID: 42, Amount: 10, PeriodDays: 1})
			if err == nil || receipt.BidID != 0 {
				t.Fatalf("invalid receipt accepted: %+v err=%v", receipt, err)
			}
		})
	}
}

func TestSubmitBidSecondCallReusesBidderID(t *testing.T) {
	var gotSelfCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/users/0.1/self/" {
			gotSelfCalls++
			w.Write([]byte(`{"status":"success","result":{"id":42}}`))
			return
		}
		w.Write([]byte(`{"status":"success","result":{"id":777,"status":"active"}}`))
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	for i := 0; i < 2; i++ {
		if _, err := c.SubmitBid(context.Background(), BidRequest{ProjectID: 1, Amount: 5, PeriodDays: 1, Description: "x"}); err != nil {
			t.Fatalf("SubmitBid #%d: %v", i+1, err)
		}
	}
	if gotSelfCalls != 1 {
		t.Errorf("self called %d times, want 1 (must cache bidder id)", gotSelfCalls)
	}
}

func TestSubmitBidErrorHidesToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-secret-123"}
	_, err := c.SubmitBid(context.Background(), BidRequest{ProjectID: 1, Amount: 5, PeriodDays: 1, Description: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "tok-secret-123") {
		t.Fatal("token leaked in error")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Errorf("error missing status: %v", err)
	}
}

// A WAF/error page may echo the Authorization header back in the body: the
// error snippet must scrub the token before it reaches logs or events.jsonl.
func TestSubmitBidErrorRedactsTokenFromBodyEcho(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied for credential Bearer tok-echo-987 at gateway", http.StatusForbidden)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-echo-987"}
	_, err := c.SubmitBid(context.Background(), BidRequest{ProjectID: 1, Amount: 5, PeriodDays: 1, Description: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "tok-echo-987") {
		t.Fatalf("token leaked in error snippet: %v", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("expected redaction marker: %v", err)
	}
}

func TestBidStatusParsesAwarded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/projects/0.1/bids/777/" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"result":{"id":777,"status":"awarded"}}`))
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	rc, err := c.BidStatus(context.Background(), 777)
	if err != nil {
		t.Fatalf("BidStatus: %v", err)
	}
	if rc.Status != "awarded" || rc.BidID != 777 {
		t.Errorf("receipt = %+v", rc)
	}
}

func TestBidStatusRejectsMissingOrNonPositiveBidID(t *testing.T) {
	for _, body := range []string{`{"result":{}}`, `{"result":{"id":0}}`, `{"result":{"id":-1}}`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(body))
			}))
			defer srv.Close()
			client := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "test-token"}
			receipt, err := client.BidStatus(context.Background(), 777)
			if err == nil || receipt.BidID != 0 {
				t.Fatalf("invalid status accepted: %+v err=%v", receipt, err)
			}
		})
	}
}

func TestSendMessagePostsBody(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/projects/0.1/messages/" {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		gotBody = r.PostFormValue("body")
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	mc, err := c.SendMessage(context.Background(), 42, "delivery message")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if mc.MessageID != 9 {
		t.Errorf("message id = %d", mc.MessageID)
	}
	if gotBody != "delivery message" {
		t.Errorf("body = %q", gotBody)
	}
}

func TestCheckBidSkillsBlocksWhenProfileMissingSkills(t *testing.T) {
	var gotProjectQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/projects/0.1/projects/40877696/":
			gotProjectQuery = r.URL.RawQuery
			w.Write([]byte(`{"result":{"id":40877696,"jobs":[{"id":39,"name":"Data Entry"},{"id":197,"name":"Word"}]}}`))
		case "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":95656208,"jobs":[{"id":292,"name":"Machine Learning (ML)"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	err := c.CheckBidSkills(context.Background(), 40877696)
	if err == nil {
		t.Fatal("expected skill gap error")
	}
	for _, want := range []string{"Data Entry", "Word"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing skill %q: %v", want, err)
		}
	}
	// The API hides a project's skills unless job_details is requested: without
	// it the jobs array comes back empty and the pre-check would silently pass.
	if !strings.Contains(gotProjectQuery, "job_details=true") {
		t.Errorf("project fetch query = %q, want job_details=true", gotProjectQuery)
	}
}

func TestCheckBidSkillsPassesWhenProfileCoversProject(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/projects/0.1/projects/42/":
			w.Write([]byte(`{"result":{"id":42,"jobs":[{"id":39,"name":"Data Entry"}]}}`))
		case "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":39,"name":"Data Entry"},{"id":292,"name":"Machine Learning (ML)"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	if err := c.CheckBidSkills(context.Background(), 42); err != nil {
		t.Fatalf("CheckBidSkills should pass: %v", err)
	}
}

func TestCheckBidSkillsPassesWhenProjectListsNoSkills(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/projects/0.1/projects/43/" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write([]byte(`{"result":{"id":43,"jobs":[]}}`))
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	if err := c.CheckBidSkills(context.Background(), 43); err != nil {
		t.Fatalf("no project skills must pass: %v", err)
	}
}

func TestCheckBidSkillsDegradesOpenOnReadFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusBadGateway)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	if err := c.CheckBidSkills(context.Background(), 42); err != nil {
		t.Fatalf("read failure must degrade open, got: %v", err)
	}
}

func TestResolveTokenPrefersEnv(t *testing.T) {
	t.Setenv("FREELANCER_OAUTH_TOKEN", "env-token")
	runner := func(service, account string) (string, error) { return "keychain-token", nil }
	if got := ResolveToken(runner); got != "env-token" {
		t.Errorf("got %q", got)
	}
	os.Unsetenv("FREELANCER_OAUTH_TOKEN")
	if got := ResolveToken(runner); got != "keychain-token" {
		t.Errorf("got %q", got)
	}
}

func TestResolveTokenUsesFreelancerOAuthKeychainAccount(t *testing.T) {
	t.Setenv("FREELANCER_OAUTH_TOKEN", "")
	var service, account string
	runner := func(serviceName, accountName string) (string, error) {
		service, account = serviceName, accountName
		return "keychain-token", nil
	}
	if got := ResolveToken(runner); got != "keychain-token" {
		t.Fatalf("got %q", got)
	}
	if service != "freelancer" || account != "oauth" {
		t.Fatalf("keychain lookup = %q/%q, want freelancer/oauth", service, account)
	}
}

func TestResolveTokenEmptyOnFailure(t *testing.T) {
	os.Unsetenv("FREELANCER_OAUTH_TOKEN")
	runner := func(service, account string) (string, error) { return "", errors.New("no entry") }
	if got := ResolveToken(runner); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestMissingBidSkillsReturnsMissingJobs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/projects/0.1/projects/44/":
			w.Write([]byte(`{"result":{"id":44,"jobs":[{"id":44,"name":"Mobile App Development"},{"id":39,"name":"Data Entry"}]}}`))
		case "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":39,"name":"Data Entry"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	missing, err := c.MissingBidSkills(context.Background(), 44)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0].ID != 44 || missing[0].Name != "Mobile App Development" {
		t.Fatalf("missing = %+v, want [{44 Mobile App Development}]", missing)
	}
}

func TestUpdateProfileSkillsSwapProtocol(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/users/0.1/self/jobs/" {
			if r.Method == http.MethodDelete {
				calls = append(calls, "DELETE "+r.URL.RawQuery)
				w.Write([]byte(`{"status":"success"}`))
				return
			}
			if r.Method == http.MethodPost {
				body, _ := io.ReadAll(r.Body)
				calls = append(calls, "POST "+string(body))
				w.Write([]byte(`{"status":"success"}`))
				return
			}
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	if err := c.UpdateProfileSkills(context.Background(), []int64{44, 1031}, []int64{22, 53}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %v, want delete then add", calls)
	}
	if calls[0] != "DELETE jobs%5B%5D=22&jobs%5B%5D=53" && calls[0] != "DELETE jobs[]=22&jobs[]=53" {
		t.Fatalf("delete call = %q, want query-param delete of 22,53", calls[0])
	}
	if !strings.Contains(calls[1], `"jobs[]":[44,1031]`) && !strings.Contains(calls[1], `"jobs[]": [44,1031]`) {
		t.Fatalf("add call = %q, want JSON body jobs[] [44,1031]", calls[1])
	}
}

func TestSwapBidSkillsAddsDirectlyWithoutEviction(t *testing.T) {
	// Real profiles hold far more skills than the eviction whitelist
	// assumes (84 observed live), so add must succeed with zero evictions.
	profile := []Job{{ID: 13, Name: "Python"}, {ID: 9, Name: "JavaScript"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/users/0.1/self/jobs/":
			if r.Method == http.MethodDelete {
				t.Error("eviction DELETE must not fire when add succeeds directly")
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if r.Method == http.MethodPost {
				w.Write([]byte(`{"status":"success"}`))
				return
			}
		case r.URL.Path == "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":13,"name":"Python"},{"id":9,"name":"JavaScript"},{"id":44,"name":"Git"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	missing := []Job{{ID: 44, Name: "Git"}, {ID: 31, Name: "Docker"}}
	added, removed, err := c.SwapBidSkills(context.Background(), missing, profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || added[0] != 44 || added[1] != 31 {
		t.Fatalf("added = %v", added)
	}
	if len(removed) != 0 {
		t.Fatalf("removed = %v, want none", removed)
	}
}

func TestSwapBidSkillsEvictsOnlyWhenAddHitsCap(t *testing.T) {
	profile := []Job{{ID: 22, Name: "Translation"}, {ID: 53, Name: "Accounting"}, {ID: 13, Name: "Python"}}
	capped := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/users/0.1/self/jobs/":
			if r.Method == http.MethodDelete {
				profile = []Job{profile[2]} // Translation + Accounting removed
				capped = false
				w.Write([]byte(`{"status":"success"}`))
				return
			}
			if r.Method == http.MethodPost {
				if capped {
					w.WriteHeader(http.StatusBadRequest)
					w.Write([]byte(`{"status":"error","message":"too many jobs"}`))
					return
				}
				w.Write([]byte(`{"status":"success"}`))
				return
			}
		case r.URL.Path == "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":13,"name":"Python"},{"id":44,"name":"Mobile App Development"},{"id":1031,"name":"Web Development"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	missing := []Job{{ID: 44, Name: "Mobile App Development"}, {ID: 1031, Name: "Web Development"}}
	added, removed, err := c.SwapBidSkills(context.Background(), missing, profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || added[0] != 44 || added[1] != 1031 {
		t.Fatalf("added = %v", added)
	}
	if len(removed) != 2 || removed[0] != 22 || removed[1] != 53 {
		t.Fatalf("removed = %v, want [22 53]", removed)
	}
}

func TestSwapBidSkillsEvictsByNameWhenWhitelistExhausted(t *testing.T) {
	// After earlier swaps the whitelist skills are gone from the profile;
	// niche skills remain droppable by name so a cap never dead-ends a bid.
	profile := []Job{
		{ID: 13, Name: "Python"},
		{ID: 777, Name: "Technical Translation"},
		{ID: 778, Name: "Bookkeeping"},
		{ID: 779, Name: "Facebook Marketing"},
	}
	capped := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/users/0.1/self/jobs/":
			if r.Method == http.MethodDelete {
				kept := profile[:0]
				for _, j := range profile {
					dropped := false
					for _, id := range []int64{777, 778, 779} {
						if j.ID == id {
							dropped = true
						}
					}
					if !dropped {
						kept = append(kept, j)
					}
				}
				profile = kept
				capped = false
				w.Write([]byte(`{"status":"success"}`))
				return
			}
			if r.Method == http.MethodPost {
				if capped {
					w.WriteHeader(http.StatusBadRequest)
					w.Write([]byte(`{"status":"error","message":"too many jobs"}`))
					return
				}
				w.Write([]byte(`{"status":"success"}`))
				return
			}
		case r.URL.Path == "/api/users/0.1/self/":
			body := `{"result":{"id":7,"jobs":[`
			for i, j := range profile {
				if i > 0 {
					body += ","
				}
				body += `{"id":` + fmt.Sprintf("%d", j.ID) + `,"name":"` + j.Name + `"}`
			}
			w.Write([]byte(body + `]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	missing := []Job{{ID: 44, Name: "Git"}, {ID: 31, Name: "Docker"}, {ID: 1031, Name: "Web Development"}}
	added, removed, err := c.SwapBidSkills(context.Background(), missing, profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 3 {
		t.Fatalf("added = %v", added)
	}
	if len(removed) != 3 {
		t.Fatalf("removed = %v, want the three niche skills", removed)
	}
	for _, id := range removed {
		if id == 13 {
			t.Fatalf("core skill Python must not be evicted: %v", removed)
		}
	}
}

func TestSwapBidSkillsFailsVisibleWhenNothingDroppable(t *testing.T) {
	profile := []Job{{ID: 13, Name: "Python"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/users/0.1/self/jobs/":
			if r.Method == http.MethodDelete {
				t.Error("eviction DELETE must not fire when nothing is droppable")
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"status":"error","message":"too many jobs"}`))
		case r.URL.Path == "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":13,"name":"Python"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "tok-123"}
	missing := []Job{{ID: 44, Name: "Git"}, {ID: 31, Name: "Docker"}}
	_, _, err := c.SwapBidSkills(context.Background(), missing, profile)
	if err == nil {
		t.Fatal("expected visible failure")
	}
	if !strings.Contains(err.Error(), "too many jobs") {
		t.Fatalf("upstream add error not propagated: %v", err)
	}
}
