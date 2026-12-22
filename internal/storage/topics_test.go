package storage

import "testing"

func TestTopicConfigurationAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	cfg := TopicConfig{
		Topic:         "wife.chores.financiallyImpactful",
		Configuration: `{"one_time":false}`,
		Escalations: map[string]string{
			"warning":  `{"levels":[{"after":"15m"}]}`,
			"critical": `{"levels":[{"after":"5m"}]}`,
		},
		AckLimits: `{"warning":"1h"}`,
	}
	if err := store.AddTopic(cfg); err != nil {
		t.Fatalf("AddTopic: %v", err)
	}

	got, err := store.GetTopicConfig(cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Configuration != cfg.Configuration || got.AckLimits != cfg.AckLimits {
		t.Fatalf("GetTopicConfig = %#v, want %#v", got, cfg)
	}
	if got.Escalations["warning"] != cfg.Escalations["warning"] {
		t.Fatalf("escalations = %#v", got.Escalations)
	}

	topics, err := store.ListTopics()
	if err != nil {
		t.Fatal(err)
	}
	if len(topics) != 1 || topics[0] != cfg.Topic {
		t.Fatalf("ListTopics = %#v", topics)
	}

	cfg.Configuration = `{"one_time":true}`
	if err := store.SaveTopicConfig(cfg); err != nil {
		t.Fatalf("SaveTopicConfig: %v", err)
	}
	if err := store.EditTopicEscalation(cfg.Topic, "warning", `{"levels":[{"after":"30m"}]}`); err != nil {
		t.Fatalf("EditTopicEscalation: %v", err)
	}
	if err := store.EditTopicAckLimits(cfg.Topic, `{"warning":"2h"}`); err != nil {
		t.Fatalf("EditTopicAckLimits: %v", err)
	}

	got, err = store.GetTopicConfig(cfg.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if got.Configuration != `{"one_time":true}` {
		t.Fatalf("configuration = %q", got.Configuration)
	}
	if got.Escalations["warning"] != `{"levels":[{"after":"30m"}]}` {
		t.Fatalf("edited escalation = %q", got.Escalations["warning"])
	}
	if got.AckLimits != `{"warning":"2h"}` {
		t.Fatalf("ack limits = %q", got.AckLimits)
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

	var remaining int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM topic_configuration WHERE topic = ?`, cfg.Topic).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatal("deleting a topic left configuration, escalations, or ack limits")
	}
}

func TestMuteSchedulesAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	added, err := store.AddMuteSchedule(MuteSchedule{
		Topic:    "wife.chores",
		Target:   "sms:alex",
		Schedule: `{"days":["sat"]}`,
	})
	if err != nil {
		t.Fatalf("AddMuteSchedule: %v", err)
	}
	listed, err := store.ListMuteSchedules()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != added.ID {
		t.Fatalf("ListMuteSchedules = %#v", listed)
	}

	added.Schedule = `{"days":["sun"]}`
	if err := store.SaveMuteSchedule(*added); err != nil {
		t.Fatalf("SaveMuteSchedule: %v", err)
	}
	listed, err = store.ListMuteSchedules()
	if err != nil {
		t.Fatal(err)
	}
	if listed[0].Schedule != `{"days":["sun"]}` {
		t.Fatalf("edited mute = %#v", listed[0])
	}

	if err := store.DeleteMuteSchedule(added.ID); err != nil {
		t.Fatalf("DeleteMuteSchedule: %v", err)
	}
	listed, err = store.ListMuteSchedules()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("mute still listed: %#v", listed)
	}
}

func TestRoutingRulesAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	added, err := store.AddRoutingRule(RoutingRule{Rule: `{"topic":"wife.chores"}`})
	if err != nil {
		t.Fatalf("AddRoutingRule: %v", err)
	}
	listed, err := store.ListRoutingRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != added.ID {
		t.Fatalf("ListRoutingRules = %#v", listed)
	}

	if err := store.SaveRoutingRules([]RoutingRule{{Rule: `{"topic":"infra"}`}}); err != nil {
		t.Fatalf("SaveRoutingRules: %v", err)
	}
	listed, err = store.ListRoutingRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Rule != `{"topic":"infra"}` {
		t.Fatalf("saved routing rules = %#v", listed)
	}

	if err := store.DeleteRoutingRule(listed[0].ID); err != nil {
		t.Fatalf("DeleteRoutingRule: %v", err)
	}
	listed, err = store.ListRoutingRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("routing rule still listed: %#v", listed)
	}
}

func TestTargetsAddEditListDelete(t *testing.T) {
	store := openTestStore(t)
	created, err := store.CreateTarget(Target{Definition: `{"channel":"slog","recipient":"ops"}`})
	if err != nil {
		t.Fatalf("CreateTarget: %v", err)
	}
	got, err := store.GetTarget(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Definition != created.Definition {
		t.Fatalf("GetTarget = %#v", got)
	}
	listed, err := store.ListTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("ListTargets = %#v", listed)
	}

	created.Definition = `{"channel":"smtp","recipient":"ops"}`
	if err := store.SaveTarget(*created); err != nil {
		t.Fatalf("SaveTarget: %v", err)
	}
	got, err = store.GetTarget(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Definition != created.Definition {
		t.Fatalf("saved target = %#v", got)
	}

	if err := store.DeleteTarget(created.ID); err != nil {
		t.Fatalf("DeleteTarget: %v", err)
	}
	got, err = store.GetTarget(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("deleted target still present: %#v", got)
	}
}
