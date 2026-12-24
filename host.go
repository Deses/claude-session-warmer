package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Deses/claude-session-warmer/internal/schedule"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// pingMaxTokens leaves room for a normal short reply. One-token pings got a 200 without starting
// the window from 2026-12-21 on.
const pingMaxTokens = 1024

type claudeMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type claudeRequest struct {
	Model     string          `json:"model"`
	MaxTokens int             `json:"max_tokens"`
	Messages  []claudeMessage `json:"messages"`
}

// sendPing sends one message through the exact account and returns the rate
// limits from a successful reply and the HTTP status. The host returns a failed
// reply as an error without its headers.
func sendPing(accountID string, settings schedule.Settings) (schedule.Limits, int, error) {
	body, err := json.Marshal(claudeRequest{
		Model:     settings.Model,
		MaxTokens: pingMaxTokens,
		Messages:  []claudeMessage{{Role: "user", Content: settings.Prompt}},
	})
	if err != nil {
		return schedule.Limits{}, 0, err
	}
	raw, err := callHost(pluginabi.MethodHostModelExecute, pluginapi.HostModelExecutionRequest{
		EntryProtocol:  "claude",
		ExitProtocol:   "claude",
		Model:          settings.Model,
		Body:           body,
		ForcedProvider: "claude",
		AuthID:         accountID,
	})
	if err != nil {
		var hostErr *hostError
		if errors.As(err, &hostErr) {
			return schedule.Limits{}, hostErr.Status, err
		}
		return schedule.Limits{}, 0, err
	}
	var resp pluginapi.HostModelExecutionResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return schedule.Limits{}, 0, fmt.Errorf("decode model response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return schedule.Limits{}, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(resp.Body), 300))
	}
	return schedule.ParseLimits(resp.Headers), resp.StatusCode, nil
}

type authListResponse struct {
	Files []pluginapi.HostAuthFileEntry `json:"files"`
}

// listClaudeAccounts returns Claude OAuth accounts sorted by display name.
func listClaudeAccounts() ([]pluginapi.HostAuthFileEntry, error) {
	raw, err := callHost(pluginabi.MethodHostAuthList, map[string]any{})
	if err != nil {
		return nil, err
	}
	var list authListResponse
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("decode auth list: %w", err)
	}
	accounts := make([]pluginapi.HostAuthFileEntry, 0, len(list.Files))
	for _, file := range list.Files {
		if (strings.TrimSpace(file.ID) == "") || !isClaudeOAuth(file) {
			continue
		}
		accounts = append(accounts, file)
	}
	sort.Slice(accounts, func(i, j int) bool {
		return strings.ToLower(accountName(accounts[i])) < strings.ToLower(accountName(accounts[j]))
	})
	return accounts, nil
}

// isClaudeOAuth excludes Claude API-key credentials, which bill per request and have no usage window.
func isClaudeOAuth(file pluginapi.HostAuthFileEntry) bool {
	claude := strings.EqualFold(strings.TrimSpace(file.Provider), "claude") || strings.EqualFold(strings.TrimSpace(file.Type), "claude")
	accountType := strings.TrimSpace(file.AccountType)
	return claude && ((accountType == "") || strings.EqualFold(accountType, "oauth"))
}

// cooldownUntil returns the retry time the host recorded for the account after a failure.
func cooldownUntil(accountID string) time.Time {
	accounts, err := listClaudeAccounts()
	if err != nil {
		return time.Time{}
	}
	for _, account := range accounts {
		if account.ID == accountID {
			return account.NextRetryAfter
		}
	}
	return time.Time{}
}

func accountName(account pluginapi.HostAuthFileEntry) string {
	for _, name := range []string{account.Email, account.Label, account.Name, account.ID} {
		if strings.TrimSpace(name) != "" {
			return name
		}
	}
	return ""
}

func hostLog(level, message string, fields map[string]any) {
	fields["plugin"] = pluginID
	_, _ = callHost(pluginabi.MethodHostLog, map[string]any{"level": level, "message": message, "fields": fields})
}

func truncate(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	for (limit > 0) && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit] + "..."
}
