package schedule

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const limitHeaderPrefix = "anthropic-ratelimit-unified-"

// Limits is what a reply's rate-limit headers say about the account. Only the
// all-models limits count; model-scoped ones are ignored because pings use another model.
type Limits struct {
	FiveHourReset  time.Time
	WeeklyReset    time.Time
	WeeklyRejected bool
	// WeeklyUtilization is the used share of the weekly limit, 1 when used up.
	// It is nil when the header is missing or unreadable.
	WeeklyUtilization *float64
}

// WeeklyReached reports whether the weekly limit is used up.
func (l Limits) WeeklyReached() bool {
	return l.WeeklyRejected || ((l.WeeklyUtilization != nil) && (*l.WeeklyUtilization >= 1))
}

// HasWeekly reports whether the headers said anything about the weekly limit.
func (l Limits) HasWeekly() bool {
	return !l.WeeklyReset.IsZero() || l.WeeklyRejected || (l.WeeklyUtilization != nil)
}

// ParseLimits reads the all-models five-hour and weekly limits from Claude
// response headers, matching header names in any letter case.
func ParseLimits(headers http.Header) Limits {
	var limits Limits
	for key, values := range headers {
		name, ok := strings.CutPrefix(strings.ToLower(key), limitHeaderPrefix)
		if !ok || (len(values) == 0) {
			continue
		}
		value := strings.TrimSpace(values[0])
		switch name {
		case "5h-reset":
			limits.FiveHourReset = parseReset(value)
		case "7d-reset":
			limits.WeeklyReset = parseReset(value)
		case "7d-status":
			limits.WeeklyRejected = strings.EqualFold(value, "rejected")
		case "7d-utilization":
			limits.WeeklyUtilization = parseUtilization(value)
		}
	}
	return limits
}

// parseReset reads Unix seconds, or RFC 3339, and returns zero for anything else.
func parseReset(raw string) time.Time {
	if seconds, err := strconv.ParseInt(raw, 10, 64); (err == nil) && (seconds > 0) {
		return time.Unix(seconds, 0).UTC()
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed.UTC()
	}
	return time.Time{}
}

func parseUtilization(raw string) *float64 {
	value, err := strconv.ParseFloat(raw, 64)
	if (err != nil) || math.IsNaN(value) || math.IsInf(value, 0) || (value < 0) {
		return nil
	}
	return &value
}
