package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Deses/claude-session-warmer/internal/schedule"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// pluginVersion is set at build time with -ldflags "-X main.pluginVersion=<version>".
var pluginVersion = "0.0.0-dev"

const (
	pluginID   = "claude-session-warmer"
	repository = "https://github.com/Deses/claude-session-warmer"

	statePath  = "/v0/management/" + pluginID + "/state"
	pingPath   = "/v0/management/" + pluginID + "/ping"
	statusPath = "/status"
)

//go:embed status.html
var statusPage []byte

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type registration struct {
	SchemaVersion uint32             `json:"schema_version"`
	Metadata      pluginapi.Metadata `json:"metadata"`
	Capabilities  struct {
		ManagementAPI bool `json:"management_api"`
		UsagePlugin   bool `json:"usage_plugin"`
	} `json:"capabilities"`
}

type managementRegistration struct {
	Routes    []managementRoute    `json:"routes"`
	Resources []managementResource `json:"resources"`
}

type managementRoute struct {
	Method      string `json:"Method"`
	Path        string `json:"Path"`
	Description string `json:"Description"`
}

type managementResource struct {
	Path        string `json:"Path"`
	Menu        string `json:"Menu"`
	Description string `json:"Description"`
}

type managementRequest struct {
	Method string `json:"Method"`
	Path   string `json:"Path"`
	Body   []byte `json:"Body"`
}

type managementResponse struct {
	StatusCode int         `json:"StatusCode"`
	Headers    http.Header `json:"Headers"`
	Body       []byte      `json:"Body"`
}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		var req lifecycleRequest
		if len(request) > 0 {
			if err := json.Unmarshal(request, &req); err != nil {
				return nil, fmt.Errorf("decode lifecycle request: %w", err)
			}
		}
		keeper.configure(schedule.ParseSettings(req.ConfigYAML))
		keeper.start()
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodPluginQuiesce:
		keeper.stop()
		return okEnvelope(map[string]any{})
	case pluginabi.MethodPluginShutdown:
		keeper.shutdown()
		return okEnvelope(map[string]any{})
	case pluginabi.MethodUsageHandle:
		if err := handleUsage(request); err != nil {
			return nil, err
		}
		return okEnvelope(map[string]any{})
	case pluginabi.MethodManagementRegister:
		return okEnvelope(managementRegistration{
			Routes: []managementRoute{
				{Method: http.MethodGet, Path: statePath, Description: "Claude accounts, daily plans and window state."},
				{Method: http.MethodPost, Path: pingPath, Description: "Ping one Claude account now."},
			},
			Resources: []managementResource{
				{Path: statusPath, Menu: "Claude Session Warmer", Description: "Starts Claude five-hour sessions on a daily plan."},
			},
		})
	case pluginabi.MethodManagementHandle:
		var req managementRequest
		if err := json.Unmarshal(request, &req); err != nil {
			return nil, fmt.Errorf("decode management request: %w", err)
		}
		return okEnvelope(handleManagement(req))
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

func pluginRegistration() registration {
	reg := registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             "Claude Session Warmer",
			Version:          pluginVersion,
			Author:           "Deses",
			GitHubRepository: repository,
			ConfigFields: []pluginapi.ConfigField{
				{Name: "model", Type: pluginapi.ConfigFieldTypeString, Description: "Model used for each ping. Defaults to " + schedule.DefaultModel + "."},
				{Name: "prompt", Type: pluginapi.ConfigFieldTypeString, Description: "Message sent with each ping. Defaults to " + schedule.DefaultPrompt + "."},
				{Name: "timezone", Type: pluginapi.ConfigFieldTypeString, Description: "IANA time zone for start times, such as Europe/Madrid. Defaults to the host's."},
				{Name: "defaults", Type: pluginapi.ConfigFieldTypeObject, Description: "Plan for every account: enabled, start (HH:MM), sessions (1-4), grace_minutes."},
				{Name: "accounts", Type: pluginapi.ConfigFieldTypeObject, Description: "Per-account overrides of the defaults, keyed by account ID."},
			},
		},
	}
	reg.Capabilities.ManagementAPI = true
	reg.Capabilities.UsagePlugin = true
	return reg
}

func handleManagement(req managementRequest) managementResponse {
	switch {
	case (req.Method == http.MethodGet) && (req.Path == "/v0/resource/plugins/"+pluginID+statusPath):
		return managementResponse{
			StatusCode: http.StatusOK,
			Headers:    http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-store"}},
			Body:       statusPage,
		}
	case (req.Method == http.MethodGet) && (req.Path == statePath):
		return jsonResponse(http.StatusOK, buildState())
	case (req.Method == http.MethodPost) && (req.Path == pingPath):
		return handlePing(req)
	default:
		return jsonResponse(http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func jsonResponse(status int, v any) managementResponse {
	body, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		body = []byte(`{"error":"encode response"}`)
	}
	return managementResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}},
		Body:       body,
	}
}
