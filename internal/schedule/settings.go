// Package schedule holds the host-independent rules of the session warmer:
// settings, the five-hour window history and the decision of when to ping.
package schedule

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"gopkg.in/yaml.v3"
)

const (
	DefaultModel        = "claude-haiku-4-5-20251001"
	DefaultPrompt       = "hi"
	DefaultStart        = "09:00"
	DefaultSessions     = 4
	DefaultGraceMinutes = 10

	// MaxSessions keeps a day's plan (sessions x five hours) inside 24 hours.
	MaxSessions     = 4
	MaxGraceMinutes = 120
)

// PlanConfig is one plan block as written in the config. Nil fields inherit
// from the defaults block.
type PlanConfig struct {
	Enabled      *bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Start        *string `yaml:"start,omitempty" json:"start,omitempty"`
	Sessions     *int    `yaml:"sessions,omitempty" json:"sessions,omitempty"`
	GraceMinutes *int    `yaml:"grace_minutes,omitempty" json:"grace_minutes,omitempty"`
}

// Plan is the effective daily plan of one account.
type Plan struct {
	Enabled      bool  `json:"enabled"`
	Start        Clock `json:"start"`
	Sessions     int   `json:"sessions"`
	GraceMinutes int   `json:"grace_minutes"`
}

// Grace is how long after a window ends the warmer waits for real traffic.
func (p Plan) Grace() time.Duration {
	return time.Duration(p.GraceMinutes) * time.Minute
}

// Settings is the plugin's block under plugins.configs.claude-session-warmer.
type Settings struct {
	Model    string                `yaml:"model" json:"model"`
	Prompt   string                `yaml:"prompt" json:"prompt"`
	Timezone string                `yaml:"timezone" json:"timezone"`
	Defaults PlanConfig            `yaml:"defaults" json:"defaults"`
	Accounts map[string]PlanConfig `yaml:"accounts" json:"accounts"`

	location *time.Location
	defaults Plan
	plans    map[string]Plan
}

// ParseSettings reads the plugin config YAML. Missing fields take defaults, so
// an unconfigured plugin warms every account from 09:00 with four sessions.
func ParseSettings(raw []byte) (Settings, error) {
	var settings Settings
	if err := yaml.Unmarshal(raw, &settings); err != nil {
		return Settings{}, err
	}
	settings.Model = strings.TrimSpace(settings.Model)
	if settings.Model == "" {
		settings.Model = DefaultModel
	}
	if strings.TrimSpace(settings.Prompt) == "" {
		settings.Prompt = DefaultPrompt
	}
	settings.Timezone = strings.TrimSpace(settings.Timezone)
	location, err := loadLocation(settings.Timezone)
	if err != nil {
		return Settings{}, err
	}
	settings.location = location

	builtIn := Plan{Enabled: true, Start: mustClock(DefaultStart), Sessions: DefaultSessions, GraceMinutes: DefaultGraceMinutes}
	settings.defaults, err = settings.Defaults.apply(builtIn)
	if err != nil {
		return Settings{}, fmt.Errorf("defaults: %w", err)
	}
	if settings.Accounts == nil {
		settings.Accounts = map[string]PlanConfig{}
	}
	settings.plans = make(map[string]Plan, len(settings.Accounts))
	for id, override := range settings.Accounts {
		plan, err := override.apply(settings.defaults)
		if err != nil {
			return Settings{}, fmt.Errorf("account %s: %w", id, err)
		}
		settings.plans[id] = plan
	}
	return settings, nil
}

// Location is the time zone the plan start times are read in.
func (s Settings) Location() *time.Location {
	if s.location == nil {
		return time.Local
	}
	return s.location
}

// DefaultPlan is the plan of every account without its own overrides.
func (s Settings) DefaultPlan() Plan {
	return s.defaults
}

// PlanFor returns the effective plan of an account.
func (s Settings) PlanFor(accountID string) Plan {
	if plan, ok := s.plans[accountID]; ok {
		return plan
	}
	return s.defaults
}

func (c PlanConfig) apply(base Plan) (Plan, error) {
	plan := base
	if c.Enabled != nil {
		plan.Enabled = *c.Enabled
	}
	if c.Start != nil {
		start, err := ParseClock(*c.Start)
		if err != nil {
			return Plan{}, err
		}
		plan.Start = start
	}
	if c.Sessions != nil {
		if (*c.Sessions < 1) || (*c.Sessions > MaxSessions) {
			return Plan{}, fmt.Errorf("sessions must be between 1 and %d, got %d", MaxSessions, *c.Sessions)
		}
		plan.Sessions = *c.Sessions
	}
	if c.GraceMinutes != nil {
		if (*c.GraceMinutes < 0) || (*c.GraceMinutes > MaxGraceMinutes) {
			return Plan{}, fmt.Errorf("grace_minutes must be between 0 and %d, got %d", MaxGraceMinutes, *c.GraceMinutes)
		}
		plan.GraceMinutes = *c.GraceMinutes
	}
	return plan, nil
}

func loadLocation(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("timezone %q: %w", name, err)
	}
	return location, nil
}

// Clock is a time of day, minute precision.
type Clock struct {
	Hour   int
	Minute int
}

// ParseClock reads "HH:MM" in 24-hour time. A single-digit hour is accepted.
func ParseClock(raw string) (Clock, error) {
	var clock Clock
	value := strings.TrimSpace(raw)
	hours, minutes, ok := strings.Cut(value, ":")
	if !ok || (len(minutes) != 2) || (len(hours) < 1) || (len(hours) > 2) {
		return Clock{}, fmt.Errorf("start must be HH:MM, got %q", raw)
	}
	if _, err := fmt.Sscanf(hours+" "+minutes, "%d %d", &clock.Hour, &clock.Minute); err != nil {
		return Clock{}, fmt.Errorf("start must be HH:MM, got %q", raw)
	}
	if (clock.Hour < 0) || (clock.Hour > 23) || (clock.Minute < 0) || (clock.Minute > 59) {
		return Clock{}, fmt.Errorf("start must be between 00:00 and 23:59, got %q", raw)
	}
	return clock, nil
}

func mustClock(raw string) Clock {
	clock, err := ParseClock(raw)
	if err != nil {
		panic(err)
	}
	return clock
}

func (c Clock) String() string {
	return fmt.Sprintf("%02d:%02d", c.Hour, c.Minute)
}

func (c Clock) MarshalText() ([]byte, error) {
	return []byte(c.String()), nil
}

func (c *Clock) UnmarshalText(text []byte) error {
	parsed, err := ParseClock(string(text))
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// On returns this time of day on the calendar date of day, in loc.
func (c Clock) On(day time.Time, loc *time.Location) time.Time {
	local := day.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), c.Hour, c.Minute, 0, 0, loc)
}
