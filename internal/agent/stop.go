package agent

import (
	"time"
)

// Contract 03 ST-04: every executor verifies the stop interface and
// records four evidence items for a forced stop — the stop request,
// the kill receipt, the actual terminal state, and the final observed
// cost. The local adapter records them on the process handle and emits
// them as a stop_evidence event right before done, so consumers
// (dispatch, frozen-run budget release) get the full record.

// StopRequest identifies why and when a stop was requested.
// Deprecated: stop-evidence recording moves to fusion-harness lifecycle hooks
// (dahai80/fusion-harness#474). Delete at P3 cutover per settlement plan section 4.
type StopRequest struct {
	Reason      string // "cancel" | "timeout" | "budget_cap"
	RequestedAt time.Time
}

// StopEvidence is the four-item contract-03 record.
type StopEvidence struct {
	Request   StopRequest
	Receipt   string  // kill mechanism actually delivered
	Terminal  string  // actual process terminal state ("killed", "exited_error", ...)
	FinalCost float64 // last observed cost before the stop
}

// recordStop captures the request and receipt at kill time; the pump
// fills the terminal state after cmd.Wait() returns.
func (h *processHandle) recordStop(reason, receipt string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stop == nil {
		h.stop = &StopEvidence{
			Request:   StopRequest{Reason: reason, RequestedAt: time.Now().UTC()},
			Receipt:   receipt,
			FinalCost: h.lastCost,
		}
	}
}

// noteCost tracks the last observed cost so a stop record carries the
// final spend even when the kill preempts the usage event.
func (h *processHandle) noteCost(cost float64) {
	h.mu.Lock()
	h.lastCost = cost
	h.mu.Unlock()
}
