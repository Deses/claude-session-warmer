package main

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Deses/claude-session-warmer/internal/schedule"
)

type accountView struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Disabled bool                `json:"disabled"`
	Plan     schedule.Plan       `json:"plan"`
	Override schedule.PlanConfig `json:"override"`
	Decision schedule.Decision   `json:"decision"`
	Window   *schedule.Window    `json:"window,omitempty"`

	LastActivityAt    *time.Time `json:"last_activity_at,omitempty"`
	LastPingAt        *time.Time `json:"last_ping_at,omitempty"`
	LastPingOK        bool       `json:"last_ping_ok"`
	LastStatus        int        `json:"last_status,omitempty"`
	LastError         string     `json:"last_error,omitempty"`
	Pinging           bool       `json:"pinging"`
	WeeklyResetAt     *time.Time `json:"weekly_reset_at,omitempty"`
	WeeklyUtilization *float64   `json:"weekly_utilization,omitempty"`
}

type stateView struct {
	Version     string        `json:"version"`
	Now         time.Time     `json:"now"`
	Timezone    string        `json:"timezone"`
	Model       string        `json:"model"`
	Prompt      string        `json:"prompt"`
	Defaults    schedule.Plan `json:"defaults"`
	MaxSessions int           `json:"max_sessions"`
	MaxGrace    int           `json:"max_grace_minutes"`
	ConfigError string        `json:"config_error,omitempty"`
	ListError   string        `json:"list_error,omitempty"`
	Accounts    []accountView `json:"accounts"`
}

func buildState() stateView {
	now := time.Now()
	settings, configError := keeper.currentSettings()
	view := stateView{
		Version:     pluginVersion,
		Now:         now.UTC(),
		Timezone:    settings.Location().String(),
		Model:       settings.Model,
		Prompt:      settings.Prompt,
		Defaults:    settings.DefaultPlan(),
		MaxSessions: schedule.MaxSessions,
		MaxGrace:    schedule.MaxGraceMinutes,
		ConfigError: configError,
		Accounts:    []accountView{},
	}
	accounts, err := listClaudeAccounts()
	if err != nil {
		view.ListError = err.Error()
		return view
	}
	keeper.mu.Lock()
	defer keeper.mu.Unlock()
	for _, account := range accounts {
		state := keeper.stateLocked(account.ID)
		item := accountView{
			ID:                account.ID,
			Name:              accountName(account),
			Disabled:          account.Disabled,
			Plan:              settings.PlanFor(account.ID),
			Override:          settings.Accounts[account.ID],
			Decision:          keeper.decideLocked(account.ID, settings, now),
			LastActivityAt:    timeOrNil(state.LastActivityAt),
			LastPingAt:        timeOrNil(state.LastPingAt),
			LastPingOK:        state.LastPingOK,
			LastStatus:        state.LastStatus,
			LastError:         state.LastError,
			Pinging:           state.Pinging,
			WeeklyResetAt:     timeOrNil(state.WeeklyReset),
			WeeklyUtilization: state.WeeklyUtilization,
		}
		if window, ok := state.History.Last(); ok {
			item.Window = &window
		}
		view.Accounts = append(view.Accounts, item)
	}
	return view
}

func handlePing(req managementRequest) managementResponse {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(req.Body, &body); (err != nil) || (body.ID == "") {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "body must be {\"id\": \"<account id>\"}"})
	}
	accounts, err := listClaudeAccounts()
	if err != nil {
		return jsonResponse(http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
	for _, account := range accounts {
		if account.ID != body.ID {
			continue
		}
		if account.Disabled {
			return jsonResponse(http.StatusConflict, map[string]string{"error": "account is disabled"})
		}
		if !keeper.claim(account.ID) {
			return jsonResponse(http.StatusConflict, map[string]string{"error": "a ping is already running for this account"})
		}
		settings, _ := keeper.currentSettings()
		keeper.ping(account, settings, schedule.ReasonManual)
		return jsonResponse(http.StatusOK, buildState())
	}
	return jsonResponse(http.StatusNotFound, map[string]string{"error": "Claude account not found"})
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
}
