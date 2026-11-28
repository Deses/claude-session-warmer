package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Deses/claude-session-warmer/internal/schedule"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// ping sends one message through the account and records the outcome.
// The caller must have claimed the account.
func (w *warmer) ping(account pluginapi.HostAuthFileEntry, settings schedule.Settings, reason schedule.Reason) {
	at := time.Now()
	limits, status, err := sendPing(account.ID, settings)
	var cooldown time.Time
	if err != nil {
		cooldown = cooldownUntil(account.ID)
	}

	w.mu.Lock()
	state := w.stateLocked(account.ID)
	state.Pinging = false
	state.LastPingAt = at
	state.LastPingOK = err == nil
	state.LastStatus = status
	state.LastError = ""
	if err != nil {
		state.LastError = err.Error()
		state.RetryAt = at.Add(retryAfterFailure)
		if retry := cooldown.Add(resetBuffer); !cooldown.IsZero() && retry.After(state.RetryAt) {
			state.RetryAt = retry
		}
	} else {
		state.RetryAt = time.Time{}
		w.observeLocked(account.ID, at, limits)
	}
	window, _ := state.History.Last()
	w.mu.Unlock()

	fields := map[string]any{"account": accountName(account), "reason": string(reason)}
	if err != nil {
		fields["error"] = err.Error()
		hostLog("warn", "Claude session warmer ping failed", fields)
		return
	}
	fields["window_end"] = window.End.Format(time.RFC3339)
	hostLog("info", "Claude session warmer ping sent", fields)
}

// handleUsage watches completed requests. A successful Claude request is what
// opens or keeps a window, so real traffic makes the next ping unnecessary.
func handleUsage(request []byte) error {
	var record pluginapi.UsageRecord
	if err := json.Unmarshal(request, &record); err != nil {
		return fmt.Errorf("decode usage record: %w", err)
	}
	if record.Failed || !record.Generate || (strings.TrimSpace(record.AuthID) == "") {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(record.Provider), "claude") {
		return nil
	}
	at := record.RequestedAt
	if at.IsZero() {
		at = time.Now()
	}
	keeper.mu.Lock()
	defer keeper.mu.Unlock()
	keeper.observeLocked(record.AuthID, at, schedule.ParseLimits(record.ResponseHeaders))
	return nil
}
