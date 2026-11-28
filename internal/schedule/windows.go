package schedule

import (
	"time"
)

const (
	// WindowLength is the length of a Claude usage window.
	WindowLength = 5 * time.Hour
	// A reported reset further ahead than a window plus this is not a five-hour reset.
	resetMaxSlack = time.Hour
	// HistoryKeep is how long ended windows are remembered. A plan spans at most a day.
	HistoryKeep = 48 * time.Hour
)

// Window is one five-hour usage window of an account. End is exact when it
// came from a reply's reset header, otherwise it is estimated as Start + 5h.
type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Exact bool      `json:"exact"`
}

// History is the windows seen for one account, oldest first.
type History struct {
	Windows []Window
}

// Observe records a successful request at time at. reset is the five-hour reset
// from the reply headers, or zero when the reply carried none. A request after
// the last window ended starts a new window; one inside it can only correct its end.
func (h *History) Observe(at time.Time, reset time.Time) {
	if !plausibleReset(at, reset) {
		reset = time.Time{}
	}
	if last, ok := h.Last(); ok && at.Before(last.End) {
		if !reset.IsZero() {
			h.Windows[len(h.Windows)-1].End = reset
			h.Windows[len(h.Windows)-1].Exact = true
		}
		return
	}
	window := Window{Start: at, End: at.Add(WindowLength)}
	if !reset.IsZero() {
		window.End = reset
		window.Exact = true
	}
	h.Windows = append(h.Windows, window)
}

// Last returns the most recent window.
func (h History) Last() (Window, bool) {
	if len(h.Windows) == 0 {
		return Window{}, false
	}
	return h.Windows[len(h.Windows)-1], true
}

// Active returns the window running at now.
func (h History) Active(now time.Time) (Window, bool) {
	last, ok := h.Last()
	if !ok || !now.Before(last.End) || now.Before(last.Start) {
		return Window{}, false
	}
	return last, true
}

// CountEndingAfter counts windows still running at t or started after it.
// Those are the sessions that belong to a plan anchored at t.
func (h History) CountEndingAfter(t time.Time) int {
	count := 0
	for _, window := range h.Windows {
		if window.End.After(t) {
			count++
		}
	}
	return count
}

// Prune forgets windows that ended before cutoff.
func (h *History) Prune(cutoff time.Time) {
	kept := h.Windows[:0]
	for _, window := range h.Windows {
		if window.End.After(cutoff) {
			kept = append(kept, window)
		}
	}
	h.Windows = kept
}

// plausibleReset rejects a reset at or before the request, which means the clocks
// disagree, and one too far ahead to be a five-hour reset.
func plausibleReset(at, reset time.Time) bool {
	if reset.IsZero() || !reset.After(at) {
		return false
	}
	return reset.Sub(at) <= (WindowLength + resetMaxSlack)
}
