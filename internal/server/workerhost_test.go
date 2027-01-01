package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/store"
	"github.com/dahai80/fusion-console/internal/worker"
)

func workerHostFixture(t *testing.T, adapter agent.Adapter) (*Server, config.AgentSettings) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	settings := config.AgentSettings{Name: "fixture", WorkDir: dir, Enabled: true, Command: filepath.Join(dir, "missing-engine")}
	cfg := &config.Config{
		Agent:        []config.AgentSettings{settings},
		Orchestrator: config.OrchestratorConfig{WorkerMemory: "off"},
	}
	return &Server{
		cfg: cfg, cfgDir: dir, store: st,
		agents: map[string]agent.Adapter{"fixture": adapter}, agentSema: make(chan struct{}, 1),
	}, settings
}

func TestWorkerHostBlocksDuplicatePersistedDispatch(t *testing.T) {
	adapter := &dispatchTestAgent{starts: make(chan agent.RunOpts, 2), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
	s, settings := workerHostFixture(t, adapter)
	s.agentSema <- struct{}{}
	args := dispatchArgs{Agent: "fixture", Task: "fixture task", fromMCP: true}
	if _, err := s.enqueueBackgroundDispatch(0, "admin", args, nil, "fixture", settings, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := s.store.ListDispatchRuns(1)
	if err != nil || len(rows) != 1 || rows[0].ID <= 0 || rows[0].Status != "queued" {
		t.Fatalf("expected queued persisted dispatch, got %v (err=%v)", rows, err)
	}
	held, err := s.workerHost.Start(t.Context(), "dispatch:row:"+strconv.FormatInt(rows[0].ID, 10), adapter, agent.RunOpts{})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Finish()
	<-adapter.starts
	<-s.agentSema
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		rows, err = s.store.ListDispatchRuns(1)
		if err != nil || len(rows) != 1 {
			t.Fatalf("expected persisted dispatch, got %v (err=%v)", rows, err)
		}
		row := rows[0]
		if row.Status == "error" || row.Status == "done" || time.Now().After(deadline) {
			if row.Status != "error" || !strings.Contains(row.Error, worker.ErrActive.Error()) || len(adapter.starts) != 0 {
				t.Fatalf("duplicate dispatch: status=%s, error=%q, new starts=%d", row.Status, row.Error, len(adapter.starts))
			}
			return
		}
	}
}

type openDispatchAdapter struct {
	dispatchTestAgent
	stream chan agent.Event
	child  chan context.Context
}

func (a *openDispatchAdapter) Run(ctx context.Context, _ agent.RunOpts) (<-chan agent.Event, error) {
	a.child <- ctx
	return a.stream, nil
}

func TestWorkerHostDispatchReturnsBeforeStreamCloses(t *testing.T) {
	for _, tt := range []struct{ name, want string }{
		{"timeout", "context deadline exceeded"},
		{"adapter error", "fixture failure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &openDispatchAdapter{stream: make(chan agent.Event, 1), child: make(chan context.Context, 1)}
			s, settings := workerHostFixture(t, a)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			args := dispatchArgs{Agent: "fixture", Task: "fixture task", runRowID: 42}
			result := make(chan error, 1)
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				_, err := s.finishDispatch(ctx, 0, "admin", "dispatch", args, nil, "fixture", settings, 0, nil, nil)
				result <- err
			}()
			closed := false
			defer func() {
				if !closed {
					close(a.stream)
				}
				<-finished
			}()
			var child context.Context
			select {
			case child = <-a.child:
			case <-ctx.Done():
				t.Fatal("adapter did not start before deadline")
			}
			if tt.name == "adapter error" {
				a.stream <- agent.Event{Type: agent.EventError, Text: tt.want}
			}
			select {
			case err := <-result:
				if err == nil || !strings.Contains(err.Error(), tt.want) || child.Err() == nil {
					t.Fatalf("dispatch error=%v, adapter context error=%v", err, child.Err())
				}
			case <-time.After(4 * time.Second):
				t.Fatal("dispatch did not return while adapter stream remained open")
			}
			other := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}
			const key = "dispatch:row:42"
			if _, err := s.workerHost.Start(t.Context(), key, other, agent.RunOpts{}); !errors.Is(err, worker.ErrActive) {
				t.Fatalf("reservation must remain active until adapter closes: %v", err)
			}
			close(a.stream)
			closed = true
			for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				run, err := s.workerHost.Start(t.Context(), key, other, agent.RunOpts{})
				if err == nil {
					run.Finish()
					return
				}
				if !errors.Is(err, worker.ErrActive) || time.Now().After(deadline) {
					t.Fatalf("reservation not reusable after close: %v", err)
				}
			}
		})
	}
}

type dispatchLifecycleAdapter struct {
	dispatchTestAgent
	start func() (<-chan agent.Event, error)
}

func (a *dispatchLifecycleAdapter) Run(context.Context, agent.RunOpts) (<-chan agent.Event, error) {
	return a.start()
}

func TestWorkerHostBoundsDrainingDispatches(t *testing.T) {
	const attempts = 2 * maxConcurrentAgentRuns
	var streams []chan agent.Event
	var mu sync.Mutex
	var dispatches sync.WaitGroup
	closing := false
	a := &dispatchLifecycleAdapter{start: func() (<-chan agent.Event, error) {
		stream := make(chan agent.Event, 1)
		stream <- agent.Event{Type: agent.EventError, Text: "fixture failure"}
		mu.Lock()
		if closing {
			close(stream)
		} else {
			streams = append(streams, stream)
		}
		mu.Unlock()
		return stream, nil
	}}
	s, settings := workerHostFixture(t, a)
	defer func() {
		mu.Lock()
		closing = true
		for _, stream := range streams {
			close(stream)
		}
		mu.Unlock()
		dispatches.Wait()
	}()
	dispatch := func(id int64) error {
		args := dispatchArgs{Agent: "fixture", Task: "fixture task", runRowID: id}
		_, err := s.finishDispatch(t.Context(), 0, "admin", "dispatch", args, nil, "fixture", settings, 0, nil, nil)
		return err
	}
	ready := make(chan struct{})
	results := make(chan error, attempts)
	launch := func(id int64) {
		dispatches.Go(func() {
			<-ready
			results <- dispatch(id)
		})
	}
	receive := func() error {
		t.Helper()
		select {
		case err := <-results:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("dispatch did not return with fake stream still open")
			return nil
		}
	}
	for id := int64(1); id <= attempts; id++ {
		launch(id)
	}
	close(ready)
	var rejected int
	for range attempts {
		err := receive()
		switch {
		case err != nil && strings.Contains(err.Error(), "dispatch capacity exhausted"):
			rejected++
		case err != nil && strings.Contains(err.Error(), "fixture failure"):
		default:
			t.Errorf("unexpected dispatch result: %v", err)
		}
	}
	if rejected != attempts-maxConcurrentAgentRuns || len(streams) != maxConcurrentAgentRuns {
		t.Fatalf("at saturation: %d rejected, %d adapter launches", rejected, len(streams))
	}
	close(streams[0])
	streams = streams[1:]
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		launch(attempts + 1)
		err := receive()
		if err != nil && strings.Contains(err.Error(), "fixture failure") {
			break
		}
		if err == nil || !strings.Contains(err.Error(), "dispatch capacity exhausted") || time.Now().After(deadline) {
			t.Fatalf("capacity not restored after close: %v", err)
		}
	}
	launch(attempts + 2)
	if err := receive(); err == nil || !strings.Contains(err.Error(), "dispatch capacity exhausted") {
		t.Fatalf("close must restore only one slot: %v", err)
	}
}

func TestWorkerHostDispatchCapacityOnFailedStarts(t *testing.T) {
	startErr := errors.New("fixture start failed")
	calls := 0
	a := &dispatchLifecycleAdapter{start: func() (<-chan agent.Event, error) {
		calls++
		if calls == 1 {
			return nil, startErr
		}
		return nil, nil
	}}
	s, settings := workerHostFixture(t, a)
	dispatch := func(ctx context.Context, id int64, want error) {
		t.Helper()
		args := dispatchArgs{Agent: "fixture", Task: "fixture task", runRowID: id}
		_, err := s.finishDispatch(ctx, 0, "admin", "dispatch", args, nil, "fixture", settings, 0, nil, nil)
		if err == nil || !strings.Contains(err.Error(), want.Error()) {
			t.Fatalf("dispatch %d: %v, want %v", id, err, want)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	dispatch(canceled, 1, context.Canceled)
	dispatch(t.Context(), 1, startErr)
	noStream := errors.New("adapter returned no event stream")
	dispatch(t.Context(), 1, noStream)
	dispatch(t.Context(), 1, worker.ErrActive)
	for id := int64(2); id <= maxConcurrentAgentRuns; id++ {
		dispatch(t.Context(), id, noStream)
	}
	dispatch(t.Context(), maxConcurrentAgentRuns+1, errors.New("dispatch capacity exhausted"))
	if calls != maxConcurrentAgentRuns+1 {
		t.Fatalf("adapter called %d times; want one start failure and %d nil streams", calls, maxConcurrentAgentRuns)
	}
}

func TestWorkerHostUpdateDrainWaitsForDispatchStream(t *testing.T) {
	stream := make(chan agent.Event, 1)
	stream <- agent.Event{Type: agent.EventError, Text: "fixture failure"}
	s, settings := workerHostFixture(t, &dispatchLifecycleAdapter{start: func() (<-chan agent.Event, error) {
		return stream, nil
	}})
	updater := filepath.Join(s.cfgDir, "updater")
	if err := os.Mkdir(updater, 0o700); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 32)
	if err := os.WriteFile(filepath.Join(updater, "drain.key"), []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		args := dispatchArgs{Agent: "fixture", Task: "fixture task", runRowID: 42}
		_, err := s.finishDispatch(t.Context(), 0, "admin", "dispatch", args, nil, "fixture", settings, 0, nil, nil)
		result <- err
	}()
	closed, returned := false, false
	defer func() {
		if !closed {
			close(stream)
		}
		if !returned {
			<-result
		}
	}()
	select {
	case err := <-result:
		returned = true
		if err == nil || !strings.Contains(err.Error(), "fixture failure") {
			t.Fatalf("dispatch error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("dispatch did not return before the adapter closed")
	}
	drain := func() int {
		r := httptest.NewRequest(http.MethodPost, "/api/console-update/drain", nil)
		r.RemoteAddr = "127.0.0.1:10000"
		r.Header.Set("X-Console-Drain", key)
		w := httptest.NewRecorder()
		s.drainForUpdate(w, r)
		return w.Code
	}
	if got := drain(); got != http.StatusConflict {
		t.Errorf("draining dispatch: HTTP %d, want conflict", got)
	}
	close(stream)
	closed = true
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got := drain()
		if got == http.StatusNoContent {
			return
		}
		if got != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("after stream close: HTTP %d, want no content", got)
		}
	}
}
