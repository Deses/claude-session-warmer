package schedule

import (
	"time"
)

// Action is what the warmer does for an account right now.
type Action string

const (
	// ActionPing sends a ping now.
	ActionPing Action = "ping"
	// ActionWait waits until At, then decides again.
	ActionWait Action = "wait"
	// ActionDone means every session of the current plan has started; the next plan begins at At.
	ActionDone Action = "done"
	// ActionOff means the account is not warmed.
	ActionOff Action = "off"
)

// Reason explains a decision on the status page.
type Reason string

const (
	ReasonDisabled       Reason = "disabled"
	ReasonPlanComplete   Reason = "plan_complete"
	ReasonPlanOver       Reason = "plan_over"
	ReasonWindowActive   Reason = "window_active"
	ReasonWeeklyLimit    Reason = "weekly_limit"
	ReasonRetry          Reason = "retry"
	ReasonGrace          Reason = "grace"
	ReasonObserving      Reason = "observing"
	ReasonNoTrafficFirst Reason = "no_window_at_start"
	ReasonNoTraffic      Reason = "no_traffic_after_grace"
	ReasonManual         Reason = "manual"
)

// Inputs is everything Decide needs to know about one account.
type Inputs struct {
	Now      time.Time
	Plan     Plan
	Location *time.Location
	History  History
	// RetryAt delays the next ping after a failed one.
	RetryAt time.Time
	// WeeklyBlockedUntil is set while the weekly limit is used up.
	WeeklyBlockedUntil time.Time
	// ObserveUntil holds off pings right after startup, when the history is
	// empty, so real traffic gets a chance to show an active window first.
	ObserveUntil time.Time
}

// Decision is the result of Decide, with the plan figures the status page shows.
type Decision struct {
	Action Action    `json:"action"`
	Reason Reason    `json:"reason"`
	At     time.Time `json:"at"`
	// Anchor is the start of the current plan, PlanEnd is Anchor + sessions x 5h,
	// and NextAnchor is the start of the next one.
	Anchor     time.Time `json:"anchor"`
	PlanEnd    time.Time `json:"plan_end"`
	NextAnchor time.Time `json:"next_anchor"`
	// Used counts the sessions of the current plan that have started.
	Used int `json:"used"`
}

// Anchors returns the start of the plan running at now (today's start, or
// yesterday's when today's has not come yet) and the start of the next one.
func Anchors(now time.Time, start Clock, loc *time.Location) (time.Time, time.Time) {
	today := start.On(now, loc)
	if now.Before(today) {
		local := now.In(loc)
		yesterday := start.On(time.Date(local.Year(), local.Month(), local.Day()-1, 12, 0, 0, 0, loc), loc)
		return yesterday, today
	}
	local := today.In(loc)
	tomorrow := start.On(time.Date(local.Year(), local.Month(), local.Day()+1, 12, 0, 0, 0, loc), loc)
	return today, tomorrow
}

// PlanEnd is when a plan anchored at anchor ends if every session runs back to back.
func PlanEnd(anchor time.Time, sessions int) time.Time {
	return anchor.Add(time.Duration(sessions) * WindowLength)
}

// LatestStart is the last moment a ping may open a session of the plan: when
// the last session would start if every earlier one waited out its grace
// period. Sessions lost to failures or restarts are not made up at night.
func LatestStart(anchor time.Time, plan Plan) time.Time {
	lastSession := PlanEnd(anchor, plan.Sessions).Add(-WindowLength)
	return lastSession.Add(time.Duration(plan.Sessions) * plan.Grace())
}

// Decide returns whether to ping an account now and, if not, until when to wait.
// The first session is pinged at the plan start unless a window is already
// running. Each later session is pinged only when the previous window ended
// and no real request opened a new one within the grace period.
func Decide(in Inputs) Decision {
	anchor, next := Anchors(in.Now, in.Plan.Start, in.Location)
	decision := Decision{
		Anchor:     anchor,
		PlanEnd:    PlanEnd(anchor, in.Plan.Sessions),
		NextAnchor: next,
		Used:       in.History.CountEndingAfter(anchor),
	}
	if !in.Plan.Enabled {
		return decision.with(ActionOff, ReasonDisabled, time.Time{})
	}
	if decision.Used >= in.Plan.Sessions {
		return decision.with(ActionDone, ReasonPlanComplete, next)
	}
	if active, ok := in.History.Active(in.Now); ok {
		return decision.with(ActionWait, ReasonWindowActive, active.End.Add(in.Plan.Grace()))
	}
	if in.Now.Before(in.WeeklyBlockedUntil) {
		return decision.with(ActionWait, ReasonWeeklyLimit, in.WeeklyBlockedUntil)
	}
	if in.Now.Before(in.RetryAt) {
		return decision.with(ActionWait, ReasonRetry, in.RetryAt)
	}

	due, waitReason, pingReason := anchor, ReasonObserving, ReasonNoTrafficFirst
	if last, ok := in.History.Last(); ok && last.End.After(anchor) {
		due, waitReason, pingReason = last.End.Add(in.Plan.Grace()), ReasonGrace, ReasonNoTraffic
	}
	if due.Before(in.ObserveUntil) {
		due, waitReason = in.ObserveUntil, ReasonObserving
	}
	latest := LatestStart(anchor, in.Plan)
	if due.After(latest) || in.Now.After(latest) {
		return decision.with(ActionDone, ReasonPlanOver, next)
	}
	if in.Now.Before(due) {
		return decision.with(ActionWait, waitReason, due)
	}
	return decision.with(ActionPing, pingReason, in.Now)
}

func (d Decision) with(action Action, reason Reason, at time.Time) Decision {
	d.Action = action
	d.Reason = reason
	d.At = at
	return d
}
