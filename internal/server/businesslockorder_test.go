package server

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestWatcherBidReconcileDeliveryLockOrder(t *testing.T) {
	tests := []struct {
		file     string
		function string
	}{
		{"businessbids.go", "handleTeamBusinessBid"},
		{"businessbids.go", "handleTeamBusinessAwardCheck"},
		{"businessdelivery.go", "handleTeamBusinessDeliveryConfirm"},
		{"businessbuilder.go", "handleTeamBusinessBuilderRun"},
		{"businesswatch.go", "businessAwardTick"},
	}
	for _, test := range tests {
		t.Run(test.function, func(t *testing.T) {
			parsed, err := parser.ParseFile(token.NewFileSet(), test.file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			var function *ast.FuncDecl
			for _, declaration := range parsed.Decls {
				candidate, ok := declaration.(*ast.FuncDecl)
				if ok && candidate.Name.Name == test.function {
					function = candidate
					break
				}
			}
			if function == nil {
				t.Fatalf("function %s missing", test.function)
			}
			accountAcquired := false
			leadHeld := false
			violation := ""
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch function := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = function.Sel.Name
				case *ast.Ident:
					name = function.Name
				}
				switch name {
				case "lockBusinessAccountChecked", "acquireBusinessAccountLock", "acquireBusinessAccountLockWithLease":
					if leadHeld {
						violation = name + " acquires account while lead lock is held"
					}
					accountAcquired = true
				case "businessLeadLock":
					if !accountAcquired {
						violation = "lead lock acquired before account lock"
					}
				case "Lock":
					if selector, ok := call.Fun.(*ast.SelectorExpr); ok {
						if identifier, ok := selector.X.(*ast.Ident); ok && (identifier.Name == "lock" || identifier.Name == "mu") {
							leadHeld = true
						}
					}
				case "Unlock":
					if selector, ok := call.Fun.(*ast.SelectorExpr); ok {
						if identifier, ok := selector.X.(*ast.Ident); ok && (identifier.Name == "lock" || identifier.Name == "mu") {
							leadHeld = false
						}
					}
				}
				return true
			})
			if violation != "" {
				t.Fatal(violation)
			}
			if !accountAcquired {
				t.Fatal("account lock acquisition missing")
			}
		})
	}
}

func TestDeliveryConfirmIndependentServersNotifyOnce(t *testing.T) {
	first, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, first)
	seedBuilderDoneLead(t, first)
	_ = postBusinessJSON(t, first, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, first, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	second := New(first.cfg, t.TempDir(), nil)
	second.businessOwnershipNow = first.businessOwnershipNow
	secondCookie := loginCookie(t, second)
	var sendCalls int
	var sendMu sync.Mutex
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sendMu.Lock()
		sendCalls++
		sendMu.Unlock()
		<-release
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(first, srv.URL, "test-secret")
	defer restore()
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, call := range []struct {
		server *Server
		cookie *http.Cookie
	}{{first, cookie}, {second, secondCookie}} {
		go func() {
			<-start
			responses <- postBusinessJSON(t, call.server, call.cookie, "/api/team/business/delivery/confirm", `{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
		}()
	}
	close(start)
	go func() {
		time.Sleep(300 * time.Millisecond)
		close(release)
	}()
	successes := 0
	conflicts := 0
	for i := 0; i < 2; i++ {
		select {
		case response := <-responses:
			switch response.Code {
			case http.StatusOK:
				successes++
			case http.StatusConflict:
				conflicts++
			default:
				t.Fatalf("delivery confirm status=%d body=%s", response.Code, response.Body.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("delivery confirm did not finish")
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("delivery successes=%d conflicts=%d, want one each", successes, conflicts)
	}
	if sendCalls != 1 {
		t.Fatalf("SendMessage calls=%d, want exactly one", sendCalls)
	}
}

func TestBidReconcileIndependentServersSettleOnce(t *testing.T) {
	first, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, first, "freelancer:40877696")
	installBidTestGuard(t, first)
	dir, err := first.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	op := &bidOperation{ID: "11111111-1111-4111-8111-111111111111", CanonicalID: "freelancer:40877696", ProjectID: 40877696, State: "manual_verify", ApprovedBy: "reviewer"}
	if err := writeBidOperation(dir, op); err != nil {
		t.Fatal(err)
	}
	second := New(first.cfg, t.TempDir(), nil)
	second.businessOwnershipNow = first.businessOwnershipNow
	secondCookie := loginCookie(t, second)
	var readsMu sync.Mutex
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			readsMu.Lock()
			<-release
			readsMu.Unlock()
			w.Write([]byte(`{"result":{"id":777,"project_id":40877696,"bidder_id":7,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(first, srv.URL, "test-secret")
	defer restore()
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, call := range []struct {
		server *Server
		cookie *http.Cookie
	}{{first, cookie}, {second, secondCookie}} {
		go func() {
			<-start
			responses <- postBusinessJSON(t, call.server, call.cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696","bid_id":777}`)
		}()
	}
	close(start)
	go func() {
		time.Sleep(300 * time.Millisecond)
		close(release)
	}()
	for i := 0; i < 2; i++ {
		select {
		case response := <-responses:
			if response.Code != http.StatusOK {
				t.Fatalf("reconcile status=%d body=%s", response.Code, response.Body.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("reconcile did not finish")
		}
	}
	operations := readTestBidOperations(t, first, "freelancer:40877696")
	if len(operations) != 1 || operations[0].State != "succeeded" {
		t.Fatalf("operations=%+v, want exactly one succeeded operation", operations)
	}
	events, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	count := bytes.Count(events, []byte(`"action":"bid_reconciled"`))
	if count != 1 {
		t.Fatalf("bid_reconciled events=%d, want exactly one; events=%s", count, events)
	}
}
