package main

import (
	"os"
	"sync"
	"time"

	"github.com/Deses/claude-session-warmer/internal/hostconfig"
	"github.com/Deses/claude-session-warmer/internal/schedule"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	// startupDelay gives the host time to finish loading auths and executors.
	startupDelay = 20 * time.Second
	tickInterval = 30 * time.Second
	// shutdownWait bounds how long shutdown waits for in-flight pings.
	shutdownWait = time.Minute
	// retryAfterFailure is the wait before retrying a failed ping.
	retryAfterFailure = 15 * time.Minute
	// resetBuffer lands a retry just past a reported reset.
	resetBuffer = time.Minute
	// weeklyRecheck is used when the weekly limit is used up and no reset time came with it.
	weeklyRecheck = 24 * time.Hour
)

var keeper = newWarmer()

type accountState struct {
	History            schedule.History
	LastActivityAt     time.Time
	LastPingAt         time.Time
	LastPingOK         bool
	LastStatus         int
	LastError          string
	RetryAt            time.Time
	WeeklyBlockedUntil time.Time
	WeeklyReset        time.Time
	WeeklyUtilization  *float64
	Pinging            bool
}

type warmer struct {
	mu          sync.Mutex
	settings    schedule.Settings
	configError string
	states      map[string]*accountState
	startedAt   time.Time
	stopCh      chan struct{}
	// background tracks the loop and its pings so shutdown can wait for host calls to finish.
	background sync.WaitGroup
	// configWarned records that an unreadable host config was already logged.
	configWarned bool
}

func newWarmer() *warmer {
	settings, _ := schedule.ParseSettings(nil)
	return &warmer{settings: settings, states: map[string]*accountState{}}
}

// configure applies new settings. Invalid settings keep the previous ones and are reported on the status page.
func (w *warmer) configure(settings schedule.Settings, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.configError = err.Error()
		return
	}
	w.settings = settings
	w.configError = ""
}

func (w *warmer) currentSettings() (schedule.Settings, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.settings, w.configError
}

func (w *warmer) start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopCh != nil {
		return
	}
	if w.startedAt.IsZero() {
		w.startedAt = time.Now()
	}
	stop := make(chan struct{})
	w.stopCh = stop
	w.background.Add(1)
	go func() {
		defer w.background.Done()
		w.run(stop)
	}()
}

func (w *warmer) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopCh != nil {
		close(w.stopCh)
		w.stopCh = nil
	}
}

// shutdown stops the loop and waits, up to shutdownWait, for background host calls to return.
func (w *warmer) shutdown() {
	w.stop()
	done := make(chan struct{})
	go func() {
		w.background.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(shutdownWait):
	}
}

func (w *warmer) run(stop <-chan struct{}) {
	timer := time.NewTimer(startupDelay)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		}
		w.tick(stop, time.Now())
		timer.Reset(tickInterval)
	}
}

// tick pings every enabled account whose decision says so. Pings run
// concurrently so one slow account does not hold up the others.
func (w *warmer) tick(stop <-chan struct{}, now time.Time) {
	if !w.hostEnablesPlugin() {
		return
	}
	accounts, err := listClaudeAccounts()
	if err != nil {
		hostLog("warn", "listing Claude accounts failed", map[string]any{"error": err.Error()})
		return
	}
	settings, _ := w.currentSettings()
	for _, due := range w.claimDue(accounts, settings, now) {
		select {
		case <-stop:
			w.release(due.account.ID)
			continue
		default:
		}
		w.background.Add(1)
		go func() {
			defer w.background.Done()
			w.ping(due.account, settings, due.reason)
		}()
	}
}

// hostEnablesPlugin reads the host config file. If the file cannot be read, as with
// database-backed configs, it assumes the plugin is enabled and logs that once.
func (w *warmer) hostEnablesPlugin() bool {
	workDir, _ := os.Getwd()
	path := hostconfig.Path(os.Args, workDir)
	raw, err := os.ReadFile(path)
	var enabled bool
	if err == nil {
		enabled, err = hostconfig.PluginEnabled(raw, pluginID)
	}
	if err != nil {
		w.mu.Lock()
		warned := w.configWarned
		w.configWarned = true
		w.mu.Unlock()
		if !warned {
			hostLog("warn", "cannot read the host config to check whether the plugin is disabled; pings continue until the host stops the plugin", map[string]any{"path": path, "error": err.Error()})
		}
		return true
	}
	return enabled
}

type dueAccount struct {
	account pluginapi.HostAuthFileEntry
	reason  schedule.Reason
}

// claimDue drops state for accounts that no longer exist and marks due accounts as pinging.
func (w *warmer) claimDue(accounts []pluginapi.HostAuthFileEntry, settings schedule.Settings, now time.Time) []dueAccount {
	w.mu.Lock()
	defer w.mu.Unlock()
	present := make(map[string]bool, len(accounts))
	var due []dueAccount
	for _, account := range accounts {
		present[account.ID] = true
		if account.Disabled {
			continue
		}
		state := w.stateLocked(account.ID)
		state.History.Prune(now.Add(-schedule.HistoryKeep))
		decision := w.decideLocked(account.ID, settings, now)
		if state.Pinging || (decision.Action != schedule.ActionPing) {
			continue
		}
		state.Pinging = true
		due = append(due, dueAccount{account: account, reason: decision.Reason})
	}
	for id := range w.states {
		if !present[id] {
			delete(w.states, id)
		}
	}
	return due
}

func (w *warmer) decideLocked(accountID string, settings schedule.Settings, now time.Time) schedule.Decision {
	state := w.stateLocked(accountID)
	plan := settings.PlanFor(accountID)
	return schedule.Decide(schedule.Inputs{
		Now:                now,
		Plan:               plan,
		Location:           settings.Location(),
		History:            state.History,
		RetryAt:            state.RetryAt,
		WeeklyBlockedUntil: state.WeeklyBlockedUntil,
		ObserveUntil:       w.startedAt.Add(plan.Grace()),
	})
}

// claim marks one account as pinging for a manual ping. It fails if a ping is already running.
func (w *warmer) claim(accountID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	state := w.stateLocked(accountID)
	if state.Pinging {
		return false
	}
	state.Pinging = true
	return true
}

func (w *warmer) release(accountID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stateLocked(accountID).Pinging = false
}

func (w *warmer) stateLocked(accountID string) *accountState {
	state, ok := w.states[accountID]
	if !ok {
		state = &accountState{}
		w.states[accountID] = state
	}
	return state
}

// observeLocked records a successful request, real or ping, and what its headers say.
func (w *warmer) observeLocked(accountID string, at time.Time, limits schedule.Limits) {
	state := w.stateLocked(accountID)
	state.History.Observe(at, limits.FiveHourReset)
	if at.After(state.LastActivityAt) {
		state.LastActivityAt = at
	}
	if !limits.HasWeekly() {
		return
	}
	state.WeeklyReset = limits.WeeklyReset
	state.WeeklyUtilization = limits.WeeklyUtilization
	state.WeeklyBlockedUntil = time.Time{}
	if limits.WeeklyReached() {
		state.WeeklyBlockedUntil = at.Add(weeklyRecheck)
		if limits.WeeklyReset.After(at) {
			state.WeeklyBlockedUntil = limits.WeeklyReset.Add(resetBuffer)
		}
	}
}
