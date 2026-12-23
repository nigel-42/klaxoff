package core

import (
	"strings"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func (h *Handler) targetMuted(target storage.LevelTarget, at time.Time) (bool, error) {
	if len(target.Mutes) == 0 {
		return false, nil
	}
	loc, err := h.serverLocation()
	if err != nil {
		return false, err
	}
	local := at.In(loc)
	for _, rule := range target.Mutes {
		if muteRuleMatches(rule, local) {
			return true, nil
		}
	}
	return false, nil
}

func (h *Handler) serverLocation() (*time.Location, error) {
	name, err := h.Store.GetTimezone()
	if err != nil {
		return nil, Temporary(err)
	}
	if name == "" {
		name = storage.DefaultTimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, nil
	}
	return loc, nil
}

func muteRuleMatches(rule storage.MuteRule, local time.Time) bool {
	if len(rule.Days) > 0 && !dayMatches(rule.Days, local) {
		return false
	}
	if rule.Date != "" && local.Format("01-02") != rule.Date {
		return false
	}
	if rule.StartTime != "" || rule.EndTime != "" {
		if !clockMatches(rule.StartTime, rule.EndTime, local) {
			return false
		}
	}
	if rule.FromAt != "" || rule.UntilAt != "" {
		if !periodMatches(rule.FromAt, rule.UntilAt, local) {
			return false
		}
	}
	return len(rule.Days) > 0 || rule.Date != "" || rule.StartTime != "" || rule.EndTime != "" || rule.FromAt != "" || rule.UntilAt != ""
}

func dayMatches(days []string, local time.Time) bool {
	want := strings.ToLower(local.Weekday().String()[:3])
	for _, day := range days {
		got := strings.ToLower(strings.TrimSpace(day))
		if len(got) >= 3 && got[:3] == want {
			return true
		}
	}
	return false
}

func clockMatches(start, end string, local time.Time) bool {
	minutes := local.Hour()*60 + local.Minute()
	startMin, startOK := parseClock(start)
	endMin, endOK := parseClock(end)
	if start != "" && !startOK {
		return false
	}
	if end != "" && !endOK {
		return false
	}
	if start == "" {
		startMin = 0
	}
	if end == "" {
		endMin = 24 * 60
	}
	if startMin == endMin {
		return true
	}
	if startMin < endMin {
		return minutes >= startMin && minutes < endMin
	}
	return minutes >= startMin || minutes < endMin
}

func parseClock(value string) (int, bool) {
	if value == "" {
		return 0, true
	}
	t, err := time.Parse("15:04", value)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func periodMatches(from, until string, local time.Time) bool {
	if from != "" {
		start, ok := parseLocalDateTime(from, local.Location())
		if !ok || local.Before(start) {
			return false
		}
	}
	if until != "" {
		end, ok := parseLocalDateTime(until, local.Location())
		if !ok || !local.Before(end) {
			return false
		}
	}
	return true
}

func parseLocalDateTime(value string, loc *time.Location) (time.Time, bool) {
	layouts := []string{
		"2006-01-02T15:04",
		"2006-01-02T15:04:05",
		time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, value, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
