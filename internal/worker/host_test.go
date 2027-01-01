package worker

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/dahai80/fusion-console/internal/agent"
)

type fakeAdapter func(context.Context, agent.RunOpts) (<-chan agent.Event, error)

func (fakeAdapter) Name() string { return "fixture" }
func (fakeAdapter) Detect() bool { return true }
func (f fakeAdapter) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	return f(ctx, opts)
}

func closedStream(context.Context, agent.RunOpts) (<-chan agent.Event, error) {
	ch := make(chan agent.Event)
	close(ch)
	return ch, nil
}

func TestWorkerHostReservesBeforeAdapterReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var host Host
		entered, proceed := make(chan struct{}), make(chan struct{})
		defer close(proceed)
		adapter := fakeAdapter(func(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
			close(entered)
			<-proceed
			return closedStream(ctx, opts)
		})
		go func() {
			r, err := host.Start(t.Context(), "a", adapter, agent.RunOpts{})
			if err != nil {
				t.Errorf("first start: %v", err)
				return
			}
			r.Finish()
		}()
		<-entered
		unexpected := false
		other := fakeAdapter(func(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
			unexpected = true
			return closedStream(ctx, opts)
		})
		if _, err := host.Start(t.Context(), "a", other, agent.RunOpts{}); !errors.Is(err, ErrActive) || unexpected {
			t.Fatalf("duplicate start: err=%v, adapter called=%v", err, unexpected)
		}
		r, err := host.Start(t.Context(), "b", fakeAdapter(closedStream), agent.RunOpts{})
		if err != nil {
			t.Fatal(err)
		}
		r.Finish()
	})
}

func TestWorkerHostWaitsForClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var host Host
		stream := make(chan agent.Event, 3)
		stream <- agent.Event{Type: agent.EventText, Text: "first"}
		stream <- agent.Event{Type: agent.EventResult, Text: "second"}
		stream <- agent.Event{Type: agent.EventDone}
		opts := agent.RunOpts{Task: "test", MaxBudgetTokens: 42, Env: map[string]string{"TEST": "value"}}
		var child context.Context
		adapter := fakeAdapter(func(ctx context.Context, got agent.RunOpts) (<-chan agent.Event, error) {
			if !reflect.DeepEqual(got, opts) {
				t.Error("adapter options changed")
			}
			child = ctx
			return stream, nil
		})
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		r, err := host.Start(parent, "a", adapter, opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []agent.Event{{Type: agent.EventText, Text: "first"}, {Type: agent.EventResult, Text: "second"}, {Type: agent.EventDone}} {
			if got := <-r.Events; got != want {
				t.Fatalf("event = %+v, want %+v", got, want)
			}
		}
		r.Cancel()
		r.Cancel()
		if child.Err() != context.Canceled || parent.Err() != nil {
			t.Fatal("cancel did not target the owner context")
		}
		finished := make(chan struct{})
		go func() { r.Finish(); close(finished) }()
		synctest.Wait()
		select {
		case <-finished:
			t.Fatal("finish completed before stream closed")
		default:
		}
		if _, err := host.Start(parent, "a", fakeAdapter(closedStream), agent.RunOpts{}); !errors.Is(err, ErrActive) {
			t.Errorf("duplicate after cancel and Done: %v", err)
		}
		stream <- agent.Event{Type: agent.EventText, Text: "late"}
		close(stream)
		<-finished
		nextStream := make(chan agent.Event)
		next, err := host.Start(parent, "a", fakeAdapter(func(ctx context.Context, _ agent.RunOpts) (<-chan agent.Event, error) {
			child = ctx
			return nextStream, nil
		}), agent.RunOpts{})
		if err != nil {
			t.Fatal(err)
		}
		defer next.Finish()
		defer close(nextStream)
		r.Cancel()
		r.Finish()
		if child.Err() != nil {
			t.Fatal("stale handle cancelled successor")
		}
		if _, err := host.Start(parent, "a", fakeAdapter(closedStream), agent.RunOpts{}); !errors.Is(err, ErrActive) {
			t.Fatalf("stale handle removed successor: %v", err)
		}
	})
}

func TestWorkerHostRejectsInvalidStarts(t *testing.T) {
	var host Host
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	unexpected := fakeAdapter(func(context.Context, agent.RunOpts) (<-chan agent.Event, error) {
		t.Fatal("invalid start called adapter")
		return nil, nil
	})
	if _, err := host.Start(ctx, "a", unexpected, agent.RunOpts{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context: %v", err)
	}
	if _, err := host.Start(t.Context(), "", unexpected, agent.RunOpts{}); err == nil {
		t.Fatal("empty key accepted")
	}
	failure := errors.New("start failed")
	if _, err := host.Start(t.Context(), "a", fakeAdapter(func(context.Context, agent.RunOpts) (<-chan agent.Event, error) {
		return nil, failure
	}), agent.RunOpts{}); !errors.Is(err, failure) {
		t.Fatalf("start error: %v", err)
	}
	r, err := host.Start(t.Context(), "a", fakeAdapter(closedStream), agent.RunOpts{})
	if err != nil {
		t.Fatalf("start failure did not roll back reservation: %v", err)
	}
	r.Finish()
}

func TestWorkerHostNilStreamFailsClosed(t *testing.T) {
	var host Host
	var child context.Context
	if _, err := host.Start(t.Context(), "a", fakeAdapter(func(ctx context.Context, _ agent.RunOpts) (<-chan agent.Event, error) {
		child = ctx
		return nil, nil
	}), agent.RunOpts{}); err == nil {
		t.Fatal("nil stream accepted")
	}
	if child.Err() != context.Canceled {
		t.Fatal("unknown execution not cancelled")
	}
	if _, err := host.Start(t.Context(), "a", fakeAdapter(closedStream), agent.RunOpts{}); !errors.Is(err, ErrActive) {
		t.Fatalf("unknown execution released reservation: %v", err)
	}
}
