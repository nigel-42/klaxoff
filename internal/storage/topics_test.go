package storage

import "testing"

func TestTopicConfigurationAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	repeat := 900
	cfg := TopicConfig{
		Topic: "wife.chores.financiallyImpactful",
		Routes: []RoutingRule{{
			Severity: "warning",
			Levels: []EscalationLevel{{
				Level:             0,
				AckTimeoutSeconds: 3600,
				AckSources:        []string{"http-ack/web"},
				Targets: []LevelTarget{{
					Adapter:          "smtp",
					Target:           "will",
					RepeatSeconds:    &repeat,
					ResolutionNotice: true,
					Mutes: []MuteRule{{
						Days: []string{"sat", "sun"},
					}},
				}},
			}},
		}, {
			Severity: "critical",
			Levels: []EscalationLevel{{
				Level: 0,
				Targets: []LevelTarget{{
					Adapter:       "smtp",
					Target:        "will",
					RepeatSeconds: &repeat,
				}},
			}},
		}},
	}
	if err := store.AddTopic(cfg); err != nil {
		t.Fatalf("AddTopic: %v", err)
	}

	got, err := store.GetTopicConfig(cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Topic != cfg.Topic || len(got.Routes) != 2 {
		t.Fatalf("GetTopicConfig = %#v, want %#v", got, cfg)
	}

	topics, err := store.ListTopics()
	if err != nil {
		t.Fatal(err)
	}
	if len(topics) != 1 || topics[0] != cfg.Topic {
		t.Fatalf("ListTopics = %#v", topics)
	}

	cfg.Routes[0].OneTime = true
	cfg.Routes[0].Levels[0].Targets[0].RepeatSeconds = nil
	if err := store.SaveTopicConfig(cfg); err != nil {
		t.Fatalf("SaveTopicConfig: %v", err)
	}
	got, err = store.GetTopicConfig(cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	rule, err := store.GetRoutingRule(cfg.Topic, "warning")
	if err != nil {
		t.Fatal(err)
	}
	if rule == nil || !rule.OneTime {
		t.Fatalf("saved one-time rule = %#v", rule)
	}
	if rule.Levels[0].Targets[0].RepeatSeconds != nil {
		t.Fatalf("one-time target stored a required repeat: %#v", rule.Levels[0].Targets[0])
	}

	if err := store.DeleteTopic(cfg.Topic); err != nil {
		t.Fatalf("DeleteTopic: %v", err)
	}
	got, err = store.GetTopicConfig(cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("deleted topic still present: %#v", got)
	}
	topics, err = store.ListTopics()
	if err != nil {
		t.Fatal(err)
	}
	if len(topics) != 0 {
		t.Fatalf("ListTopics after delete = %#v", topics)
	}

	for _, table := range []string{"routing_rules", "escalation_levels", "level_ack_sources", "level_targets", "mute_rules"} {
		var remaining int
		if err := store.db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE topic = ?`, cfg.Topic).Scan(&remaining); err != nil {
			t.Fatal(err)
		}
		if remaining != 0 {
			t.Fatalf("deleting a topic left rows in %s", table)
		}
	}
}

func TestOneTimeRouteDoesNotRequireRepeatSeconds(t *testing.T) {
	store := openTestStore(t)
	if err := store.AddTopic(TopicConfig{
		Topic: "wife.chores",
		Routes: []RoutingRule{{
			Severity: "info",
			OneTime:  true,
			Levels: []EscalationLevel{{
				Level: 0,
				Targets: []LevelTarget{{
					Adapter: "slog",
					Target:  "ops",
				}},
			}},
		}},
	}); err != nil {
		t.Fatalf("one-time topic without repeat: %v", err)
	}

	repeatMissing := TopicConfig{
		Topic: "infra.storage",
		Routes: []RoutingRule{{
			Severity: "critical",
			Levels: []EscalationLevel{{
				Level: 0,
				Targets: []LevelTarget{{
					Adapter: "slog",
					Target:  "ops",
				}},
			}},
		}},
	}
	if err := store.AddTopic(repeatMissing); err == nil {
		t.Fatal("case route without repeat interval should fail")
	}
}

func TestMuteRulesStayOnLevelTargets(t *testing.T) {
	store := openTestStore(t)
	repeat := 60
	if err := store.AddTopic(TopicConfig{
		Topic: "wife.chores",
		Routes: []RoutingRule{{
			Severity: "info",
			Levels: []EscalationLevel{{
				Level: 0,
				Targets: []LevelTarget{{
					Adapter:       "sms",
					Target:        "alex",
					RepeatSeconds: &repeat,
					Mutes: []MuteRule{
						{Days: []string{"sat"}},
						{StartTime: "22:00", EndTime: "07:00"},
					},
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListMuteRules("wife.chores", "info", 0, "sms", "alex")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || listed[0].Days[0] != "sat" || listed[1].StartTime != "22:00" {
		t.Fatalf("ListMuteRules = %#v", listed)
	}
}

func TestRoutingRulesAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	repeat := 30
	added, err := store.AddRoutingRule(RoutingRule{
		Topic:    "wife.chores",
		Severity: "info",
		OneTime:  true,
		Levels: []EscalationLevel{{
			Level: 0,
			Targets: []LevelTarget{{
				Adapter: "slog",
				Target:  "ops",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("AddRoutingRule: %v", err)
	}
	listed, err := store.ListRoutingRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Topic != added.Topic {
		t.Fatalf("ListRoutingRules = %#v", listed)
	}

	if err := store.SaveRoutingRules([]RoutingRule{{
		Topic:    "infra",
		Severity: "critical",
		Levels: []EscalationLevel{{
			Level: 0,
			Targets: []LevelTarget{{
				Adapter:       "slog",
				Target:        "ops",
				RepeatSeconds: &repeat,
			}},
		}},
	}}); err != nil {
		t.Fatalf("SaveRoutingRules: %v", err)
	}
	listed, err = store.ListRoutingRules()
	if err != nil {
		t.Fatal(err)
	}
	foundInfra := false
	for _, rule := range listed {
		if rule.Topic == "infra" && rule.Severity == "critical" {
			foundInfra = true
		}
	}
	if !foundInfra {
		t.Fatalf("saved routing rules = %#v", listed)
	}

	if err := store.DeleteRoutingRule("infra", "critical"); err != nil {
		t.Fatalf("DeleteRoutingRule: %v", err)
	}
}

func TestTargetsAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	quantity := 3
	period := 3600
	created, err := store.CreateTarget(Target{
		Adapter:                    "slog",
		Name:                       "ops",
		ConsolidationQuantity:      &quantity,
		ConsolidationPeriodSeconds: &period,
	})
	if err != nil {
		t.Fatalf("CreateTarget: %v", err)
	}
	got, err := store.GetTarget(created.Adapter, created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Name != created.Name || got.ConsolidationQuantity == nil || *got.ConsolidationQuantity != 3 {
		t.Fatalf("GetTarget = %#v", got)
	}
	listed, err := store.ListTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Name != created.Name {
		t.Fatalf("ListTargets = %#v", listed)
	}

	quantity = 5
	created.ConsolidationQuantity = &quantity
	if err := store.SaveTarget(*created); err != nil {
		t.Fatalf("SaveTarget: %v", err)
	}
	got, err = store.GetTarget(created.Adapter, created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got.ConsolidationQuantity == nil || *got.ConsolidationQuantity != 5 {
		t.Fatalf("saved target = %#v", got)
	}

	if err := store.DeleteTarget(created.Adapter, created.Name); err != nil {
		t.Fatalf("DeleteTarget: %v", err)
	}
	got, err = store.GetTarget(created.Adapter, created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("deleted target still present: %#v", got)
	}
}

func TestSeedTopicsIfMissingLeavesStoredTopics(t *testing.T) {
	store := openTestStore(t)
	repeat := 60
	stored := TopicConfig{
		Topic: "wife.chores",
		Routes: []RoutingRule{{
			Severity: "info",
			OneTime:  true,
			Levels:   []EscalationLevel{{Level: 0}},
		}},
	}
	if err := store.AddTopic(stored); err != nil {
		t.Fatal(err)
	}

	if err := store.SeedTopicsIfMissing([]TopicConfig{
		{
			Topic: "wife.chores",
			Routes: []RoutingRule{{
				Severity: "critical",
				Levels: []EscalationLevel{{
					Level: 0,
					Targets: []LevelTarget{{
						Adapter:       "slog",
						Target:        "ops",
						RepeatSeconds: &repeat,
					}},
				}},
			}},
		},
		{
			Topic: "infra.storage",
			Routes: []RoutingRule{{
				Severity: "critical",
				Levels: []EscalationLevel{{
					Level: 0,
					Targets: []LevelTarget{{
						Adapter:       "slog",
						Target:        "ops",
						RepeatSeconds: &repeat,
					}},
				}},
			}},
		},
	}); err != nil {
		t.Fatalf("SeedTopicsIfMissing: %v", err)
	}

	chores, err := store.GetTopicConfig("wife.chores")
	if err != nil {
		t.Fatal(err)
	}
	if chores == nil || len(chores.Routes) != 1 || chores.Routes[0].Severity != "info" {
		t.Fatalf("seed overwrote stored topic: %#v", chores)
	}
	infra, err := store.GetTopicConfig("infra.storage")
	if err != nil {
		t.Fatal(err)
	}
	if infra == nil || len(infra.Routes) != 1 {
		t.Fatalf("seed missed new topic: %#v", infra)
	}
}

func TestUnusedTopicTablesAreGone(t *testing.T) {
	store := openTestStore(t)
	for _, name := range []string{"topic_configuration", "mute_schedules"} {
		var found string
		err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&found)
		if err == nil {
			t.Fatalf("unused table %s is still present", name)
		}
	}
}
