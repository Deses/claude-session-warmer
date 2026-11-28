package schedule

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

var madrid = mustLocation("Europe/Madrid")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func at(day, hour, minute int) time.Time {
	return time.Date(2026, time.November, day, hour, minute, 0, 0, madrid)
}

func plan(start string, sessions, grace int) Plan {
	return Plan{Enabled: true, Start: mustClock(start), Sessions: sessions, GraceMinutes: grace}
}

func decide(now time.Time, p Plan, history History) Decision {
	return Decide(Inputs{Now: now, Plan: p, Location: madrid, History: history})
}

func expect(t *testing.T, got Decision, action Action, reason Reason, when time.Time) {
	t.Helper()
	if (got.Action != action) || (got.Reason != reason) || !got.At.Equal(when) {
		t.Fatalf("got %s/%s at %s, want %s/%s at %s", got.Action, got.Reason, got.At.In(madrid), action, reason, when.In(madrid))
	}
}

func TestFirstSessionPingsAtStart(t *testing.T) {
	p := plan("09:00", 4, 10)
	expect(t, decide(at(28, 8, 30), p, History{}), ActionDone, ReasonPlanOver, at(28, 9, 0))
	expect(t, decide(at(28, 9, 0), p, History{}), ActionPing, ReasonNoTrafficFirst, at(28, 9, 0))
}

func TestNoSessionStartsPastTheLatestStart(t *testing.T) {
	var h History
	h.Observe(at(28, 9, 0), time.Time{})
	h.Observe(at(28, 14, 10), time.Time{})
	p := plan("09:00", 3, 10)
	// Latest start: 09:00 + 3 x 5h - 5h + 3 x 10m = 19:30. Session 2 ends 19:10, due 19:20.
	expect(t, decide(at(28, 19, 20), p, h), ActionPing, ReasonNoTraffic, at(28, 19, 20))
	p.GraceMinutes = 0
	// Latest start 19:00, due 19:10.
	expect(t, decide(at(28, 19, 10), p, h), ActionDone, ReasonPlanOver, at(29, 9, 0))
}

func TestWindowAlreadyRunningAtStartCountsAsFirstSession(t *testing.T) {
	var h History
	h.Observe(at(28, 7, 0), time.Time{})
	got := decide(at(28, 9, 0), plan("09:00", 4, 10), h)
	expect(t, got, ActionWait, ReasonWindowActive, at(28, 12, 10))
	if got.Used != 1 {
		t.Fatalf("used = %d, want 1", got.Used)
	}
}

func TestPingsAfterGraceWhenNoRealTraffic(t *testing.T) {
	var h History
	h.Observe(at(28, 9, 0), at(28, 14, 0))
	p := plan("09:00", 4, 10)
	expect(t, decide(at(28, 14, 5), p, h), ActionWait, ReasonGrace, at(28, 14, 10))
	expect(t, decide(at(28, 14, 10), p, h), ActionPing, ReasonNoTraffic, at(28, 14, 10))
}

func TestRealTrafficAfterResetSkipsThePing(t *testing.T) {
	var h History
	h.Observe(at(28, 9, 0), at(28, 14, 0))
	h.Observe(at(28, 14, 3), time.Time{})
	got := decide(at(28, 14, 10), plan("09:00", 4, 10), h)
	expect(t, got, ActionWait, ReasonWindowActive, at(28, 19, 13))
	if got.Used != 2 {
		t.Fatalf("used = %d, want 2", got.Used)
	}
}

func TestStopsAfterPlannedSessionsUntilNextDay(t *testing.T) {
	var h History
	for _, start := range []time.Time{at(28, 9, 0), at(28, 14, 10), at(28, 19, 20)} {
		h.Observe(start, time.Time{})
	}
	expect(t, decide(at(29, 0, 30), plan("09:00", 3, 10), h), ActionDone, ReasonPlanComplete, at(29, 9, 0))
}

func TestBeforeTodaysStartBelongsToYesterdaysPlan(t *testing.T) {
	var h History
	h.Observe(at(27, 9, 0), at(27, 14, 0))
	got := decide(at(28, 2, 0), plan("09:00", 2, 10), h)
	if !got.Anchor.Equal(at(27, 9, 0)) || !got.NextAnchor.Equal(at(28, 9, 0)) {
		t.Fatalf("anchors %s / %s", got.Anchor, got.NextAnchor)
	}
	expect(t, got, ActionDone, ReasonPlanOver, at(28, 9, 0))
	if got.Used != 1 {
		t.Fatalf("used = %d, want 1", got.Used)
	}
}

func TestPlanEndIsSessionsTimesFiveHours(t *testing.T) {
	got := decide(at(28, 10, 0), plan("09:00", 4, 10), History{})
	if !got.PlanEnd.Equal(at(29, 5, 0)) {
		t.Fatalf("plan end %s, want 05:00 next day", got.PlanEnd.In(madrid))
	}
}

func TestDisabledPlanNeverPings(t *testing.T) {
	p := plan("09:00", 4, 10)
	p.Enabled = false
	expect(t, decide(at(28, 9, 0), p, History{}), ActionOff, ReasonDisabled, time.Time{})
}

func TestWaitsForRetryAndWeeklyLimit(t *testing.T) {
	p := plan("09:00", 4, 10)
	retry := Decide(Inputs{Now: at(28, 9, 0), Plan: p, Location: madrid, RetryAt: at(28, 9, 15)})
	expect(t, retry, ActionWait, ReasonRetry, at(28, 9, 15))
	weekly := Decide(Inputs{Now: at(28, 9, 0), Plan: p, Location: madrid, WeeklyBlockedUntil: at(30, 12, 0)})
	expect(t, weekly, ActionWait, ReasonWeeklyLimit, at(30, 12, 0))
}

func TestObservesAfterStartupBeforeFirstPing(t *testing.T) {
	in := Inputs{Now: at(28, 15, 0), Plan: plan("09:00", 4, 10), Location: madrid, ObserveUntil: at(28, 15, 10)}
	expect(t, Decide(in), ActionWait, ReasonObserving, at(28, 15, 10))
	in.Now = at(28, 15, 10)
	expect(t, Decide(in), ActionPing, ReasonNoTrafficFirst, at(28, 15, 10))
}

func TestAnchorsAcrossDaylightSavingChange(t *testing.T) {
	// Europe/Madrid falls back early on 2026-10-25, so 09:00 to 09:00 spans 25 hours.
	now := time.Date(2026, time.October, 24, 10, 0, 0, 0, madrid)
	anchor, next := Anchors(now, mustClock("09:00"), madrid)
	if (anchor.In(madrid).Hour() != 9) || (next.In(madrid).Hour() != 9) || (next.Sub(anchor) != 25*time.Hour) {
		t.Fatalf("anchors %s / %s", anchor.In(madrid), next.In(madrid))
	}
}

func TestObserveCorrectsEstimatedEndFromHeaders(t *testing.T) {
	var h History
	h.Observe(at(28, 9, 23), time.Time{})
	h.Observe(at(28, 10, 0), at(28, 14, 0))
	if len(h.Windows) != 1 || !h.Windows[0].End.Equal(at(28, 14, 0)) || !h.Windows[0].Exact {
		t.Fatalf("windows %+v", h.Windows)
	}
}

func TestObserveIgnoresImplausibleReset(t *testing.T) {
	var h History
	h.Observe(at(28, 9, 0), at(30, 9, 0))
	if !h.Windows[0].End.Equal(at(28, 14, 0)) || h.Windows[0].Exact {
		t.Fatalf("windows %+v", h.Windows)
	}
}

func TestPruneDropsOldWindows(t *testing.T) {
	var h History
	h.Observe(at(25, 9, 0), time.Time{})
	h.Observe(at(28, 9, 0), time.Time{})
	h.Prune(at(28, 9, 0).Add(-HistoryKeep))
	if len(h.Windows) != 1 {
		t.Fatalf("windows %+v", h.Windows)
	}
}

func TestParseSettingsDefaultsAndOverrides(t *testing.T) {
	raw := []byte(strings.Join([]string{
		"timezone: Europe/Madrid",
		"defaults:",
		"  start: \"08:30\"",
		"accounts:",
		"  acc-b:",
		"    enabled: false",
		"  acc-c:",
		"    sessions: 2",
		"    grace_minutes: 30",
	}, "\n"))
	settings, err := ParseSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := settings.PlanFor("acc-a"); (got.Start.String() != "08:30") || (got.Sessions != DefaultSessions) || !got.Enabled {
		t.Fatalf("acc-a %+v", got)
	}
	if settings.PlanFor("acc-b").Enabled {
		t.Fatal("acc-b should be off")
	}
	if got := settings.PlanFor("acc-c"); (got.Start.String() != "08:30") || (got.Sessions != 2) || (got.GraceMinutes != 30) {
		t.Fatalf("acc-c %+v", got)
	}
	if settings.Model != DefaultModel || settings.Location().String() != "Europe/Madrid" {
		t.Fatalf("settings %+v", settings)
	}
}

func TestParseSettingsRejectsBadValues(t *testing.T) {
	for _, raw := range []string{
		"defaults: {sessions: 5}",
		"defaults: {sessions: 0}",
		"defaults: {start: \"25:00\"}",
		"defaults: {start: \"9am\"}",
		"accounts: {x: {grace_minutes: -1}}",
		"timezone: Mars/Olympus",
	} {
		if _, err := ParseSettings([]byte(raw)); err == nil {
			t.Errorf("%q: want an error", raw)
		}
	}
}

func TestParseLimits(t *testing.T) {
	headers := http.Header{
		"Anthropic-Ratelimit-Unified-5h-Reset":       {"1795849200"},
		"Anthropic-Ratelimit-Unified-7d-Utilization": {"1.0"},
		"Anthropic-Ratelimit-Unified-7d-Reset":       {"1796000000"},
	}
	limits := ParseLimits(headers)
	if !limits.FiveHourReset.Equal(time.Unix(1795849200, 0)) || !limits.WeeklyReached() || !limits.HasWeekly() {
		t.Fatalf("limits %+v", limits)
	}
}
