package worker

import (
	"context"
	"errors"
	"log"
	"sync"

	"github.com/dahai80/fusion-console/internal/agent"
)

var (
	ErrActive        = errors.New("worker execution already active")
	ErrNoEventStream = errors.New("worker adapter returned no event stream")
)

type Host struct {
	mu     sync.Mutex
	active map[string]*Run
}

type Run struct {
	Events <-chan agent.Event
	cancel context.CancelFunc
	finish sync.Once
	host   *Host
	key    string
}

func (h *Host) Start(ctx context.Context, key string, adapter agent.Adapter, opts agent.RunOpts) (*Run, error) {
	if key == "" {
		return nil, errors.New("worker execution key is empty")
	}
	child, cancel := context.WithCancel(ctx)
	r := &Run{cancel: cancel, host: h, key: key}
	h.mu.Lock()
	if _, active := h.active[key]; active {
		h.mu.Unlock()
		cancel()
		return nil, ErrActive
	}
	if h.active == nil {
		h.active = make(map[string]*Run)
	}
	h.active[key] = r
	h.mu.Unlock()
	if err := child.Err(); err != nil {
		cancel()
		r.release()
		return nil, err
	}

	events, err := adapter.Run(child, opts)
	if err != nil {
		cancel()
		r.release()
		return nil, err
	}
	if events == nil {
		cancel()
		// Without a stream there is no evidence that the execution stopped.
		log.Print("worker host: adapter returned no event stream; reservation retained")
		return nil, ErrNoEventStream
	}
	r.Events = events
	return r, nil
}

func (r *Run) Cancel() { r.cancel() }

func (r *Run) Finish() {
	r.finish.Do(func() {
		r.Cancel()
		for range r.Events {
		}
		r.release()
	})
}

func (r *Run) release() {
	r.host.mu.Lock()
	defer r.host.mu.Unlock()
	if r.host.active[r.key] == r {
		delete(r.host.active, r.key)
	}
}
