package main

import (
	"sort"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func topicSeedsFromConfig(cfg config.Config) []storage.TopicConfig {
	if len(cfg.SetupTopics) == 0 {
		return nil
	}
	names := make([]string, 0, len(cfg.SetupTopics))
	for topic := range cfg.SetupTopics {
		names = append(names, topic)
	}
	sort.Strings(names)

	out := make([]storage.TopicConfig, 0, len(names))
	for _, topic := range names {
		seed := cfg.SetupTopics[topic]
		cfgTopic := storage.TopicConfig{Topic: topic}
		for _, route := range seed.Routes {
			rule := storage.RoutingRule{
				Topic:    topic,
				Severity: route.Severity,
				OneTime:  route.OneTime,
			}
			for _, level := range route.Levels {
				item := storage.EscalationLevel{
					Level:             level.Level,
					DurationSeconds:   level.DurationSeconds,
					SkipCrossTopic:    level.SkipCrossTopic,
					AckTimeoutSeconds: level.AckTimeoutSeconds,
					AckSources:        append([]string(nil), level.AckSources...),
				}
				for _, target := range level.Targets {
					adapter, name := target.Adapter, target.Target
					if target.Adapter == "" {
						adapter, name = splitKindName(target.Target, target.Adapter, target.Target)
					}
					lt := storage.LevelTarget{
						Adapter:                    adapter,
						Target:                     name,
						RepeatSeconds:              target.RepeatSeconds,
						ResolutionNotice:           target.ResolutionNotice,
						ConsolidationQuantity:      target.ConsolidationQuantity,
						ConsolidationPeriodSeconds: target.ConsolidationPeriodSeconds,
					}
					for i, mute := range target.Mutes {
						lt.Mutes = append(lt.Mutes, storage.MuteRule{
							Position:  i,
							Days:      mute.Days,
							StartTime: mute.StartTime,
							EndTime:   mute.EndTime,
							Date:      mute.Date,
							FromAt:    mute.FromAt,
							UntilAt:   mute.UntilAt,
						})
					}
					item.Targets = append(item.Targets, lt)
				}
				rule.Levels = append(rule.Levels, item)
			}
			if len(rule.Levels) == 0 {
				rule.Levels = []storage.EscalationLevel{{Level: 0}}
			}
			cfgTopic.Routes = append(cfgTopic.Routes, rule)
		}
		out = append(out, cfgTopic)
	}
	return out
}
