package core

import (
	"strings"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// Settings is the stored ongoing core configuration.
type Settings struct {
	Timezone                       string
	MessageLogMaxDays              int
	MessageLogMaxSize              int64
	MessageLogPruneIntervalSeconds int
	ActionTokenMaxPerTarget        *int
	ActionTokenTTL                 *string
}

// SettingsPatch is a partial settings update. Omitted keys stay unchanged.
type SettingsPatch struct {
	Timezone                       *string
	MessageLogMaxDays              *int
	MessageLogMaxSize              *int64
	MessageLogPruneIntervalSeconds *int
	ActionTokenMaxPerTarget        *int
	ActionTokenTTL                 *string
}

// GetSettings reads the stored ongoing settings.
func (h *Handler) GetSettings() (Settings, error) {
	timezone, err := h.Store.GetTimezone()
	if err != nil {
		return Settings{}, Temporary(err)
	}
	retention, err := h.Store.GetRetentionSettings()
	if err != nil {
		return Settings{}, Temporary(err)
	}
	interval, err := h.Store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		return Settings{}, Temporary(err)
	}
	tokens, err := h.Store.GetActionTokenRetention()
	if err != nil {
		return Settings{}, Temporary(err)
	}
	out := Settings{
		Timezone:                       timezone,
		MessageLogMaxDays:              retention.MessageLogMaxDays,
		MessageLogMaxSize:              retention.MessageLogMaxSize,
		MessageLogPruneIntervalSeconds: interval,
	}
	if tokens.TTL > 0 {
		ttl := tokens.TTL.String()
		out.ActionTokenTTL = &ttl
		return out, nil
	}
	max := tokens.MaxPerTarget
	out.ActionTokenMaxPerTarget = &max
	return out, nil
}

// SaveSettings applies a settings patch. Timezone names are validated with
// time.LoadLocation before they are stored.
func (h *Handler) SaveSettings(patch SettingsPatch) (Settings, error) {
	if patch.ActionTokenMaxPerTarget != nil && patch.ActionTokenTTL != nil {
		return Settings{}, Invalid("action token retention cannot set both count and TTL")
	}
	if patch.Timezone != nil {
		name := strings.TrimSpace(*patch.Timezone)
		if name == "" {
			return Settings{}, Invalid("timezone is required")
		}
		if _, err := time.LoadLocation(name); err != nil {
			return Settings{}, Invalid("timezone must be a valid IANA name")
		}
		if err := h.Store.SetTimezone(name); err != nil {
			return Settings{}, Temporary(err)
		}
	}
	if patch.MessageLogMaxDays != nil {
		if err := h.Store.SetMessageLogMaxDays(*patch.MessageLogMaxDays); err != nil {
			return Settings{}, Invalid(err.Error())
		}
	}
	if patch.MessageLogMaxSize != nil {
		if err := h.Store.SetMessageLogMaxSize(*patch.MessageLogMaxSize); err != nil {
			return Settings{}, Invalid(err.Error())
		}
	}
	if patch.MessageLogPruneIntervalSeconds != nil {
		if err := h.Store.SetMessageLogPruneIntervalSeconds(*patch.MessageLogPruneIntervalSeconds); err != nil {
			return Settings{}, Invalid(err.Error())
		}
	}
	if patch.ActionTokenMaxPerTarget != nil {
		if err := h.Store.SaveActionTokenRetention(storage.ActionTokenRetention{MaxPerTarget: *patch.ActionTokenMaxPerTarget}); err != nil {
			return Settings{}, Temporary(err)
		}
	}
	if patch.ActionTokenTTL != nil {
		ttl, err := time.ParseDuration(strings.TrimSpace(*patch.ActionTokenTTL))
		if err != nil || ttl <= 0 {
			return Settings{}, Invalid("action_token_ttl must be a positive Go duration")
		}
		if err := h.Store.SaveActionTokenRetention(storage.ActionTokenRetention{TTL: ttl}); err != nil {
			return Settings{}, Temporary(err)
		}
	}
	return h.GetSettings()
}

// SaveTargetConsolidation updates cross-topic consolidation on a published target.
// Both quantity and period nil clears the cross-topic rule.
func (h *Handler) SaveTargetConsolidation(adapter, name string, quantity, period *int) error {
	if strings.TrimSpace(adapter) == "" || strings.TrimSpace(name) == "" {
		return Invalid("adapter and target are required")
	}
	existing, err := h.Store.GetTarget(adapter, name)
	if err != nil {
		return Temporary(err)
	}
	if existing == nil {
		return ErrNotFound
	}
	if (quantity == nil) != (period == nil) {
		return Invalid("consolidation_quantity and consolidation_period_seconds must both be set or both be null")
	}
	if quantity != nil && (*quantity <= 0 || *period <= 0) {
		return Invalid("consolidation quantity and period must be positive")
	}
	existing.ConsolidationQuantity = quantity
	existing.ConsolidationPeriodSeconds = period
	if err := h.Store.SaveTarget(*existing); err != nil {
		return Temporary(err)
	}
	return nil
}
