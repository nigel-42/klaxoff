package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// GetTopicConfig returns the full configuration for a topic.
func (s *Store) GetTopicConfig(topic string) (*TopicConfig, error) {
	var cfg TopicConfig
	var escalations string
	err := s.db.QueryRow(`
		SELECT topic, configuration, escalations, ack_limits
		FROM topic_configuration WHERE topic = ?
	`, topic).Scan(&cfg.Topic, &cfg.Configuration, &escalations, &cfg.AckLimits)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get topic config: %w", err)
	}
	parsed, err := decodeEscalations(escalations)
	if err != nil {
		return nil, fmt.Errorf("get topic config: %w", err)
	}
	cfg.Escalations = parsed
	return &cfg, nil
}

// SaveTopicConfig writes the full configuration for an existing topic.
func (s *Store) SaveTopicConfig(cfg TopicConfig) error {
	if cfg.Topic == "" {
		return fmt.Errorf("save topic config: topic is required")
	}
	escalations, err := encodeEscalations(cfg.Escalations)
	if err != nil {
		return fmt.Errorf("save topic config: %w", err)
	}
	res, err := s.db.Exec(`
		UPDATE topic_configuration
		SET configuration = ?, escalations = ?, ack_limits = ?
		WHERE topic = ?
	`, cfg.Configuration, escalations, cfg.AckLimits, cfg.Topic)
	if err != nil {
		return fmt.Errorf("save topic config: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("save topic config: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("save topic config: topic %q not found", cfg.Topic)
	}
	return nil
}

// ListTopics returns stored topic names.
func (s *Store) ListTopics() ([]string, error) {
	rows, err := s.db.Query(`SELECT topic FROM topic_configuration ORDER BY topic`)
	if err != nil {
		return nil, fmt.Errorf("list topics: %w", err)
	}
	defer rows.Close()

	var topics []string
	for rows.Next() {
		var topic string
		if err := rows.Scan(&topic); err != nil {
			return nil, fmt.Errorf("list topics: %w", err)
		}
		topics = append(topics, topic)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list topics: %w", err)
	}
	if topics == nil {
		topics = []string{}
	}
	return topics, nil
}

// AddTopic inserts a new topic and its full configuration.
func (s *Store) AddTopic(cfg TopicConfig) error {
	if cfg.Topic == "" {
		return fmt.Errorf("add topic: topic is required")
	}
	escalations, err := encodeEscalations(cfg.Escalations)
	if err != nil {
		return fmt.Errorf("add topic: %w", err)
	}
	if _, err := s.db.Exec(`
		INSERT INTO topic_configuration (topic, configuration, escalations, ack_limits)
		VALUES (?, ?, ?, ?)
	`, cfg.Topic, cfg.Configuration, escalations, cfg.AckLimits); err != nil {
		return fmt.Errorf("add topic: %w", err)
	}
	return nil
}

// DeleteTopic removes a topic and its whole configuration, including
// escalation definitions and ack limits.
func (s *Store) DeleteTopic(topic string) error {
	res, err := s.db.Exec(`DELETE FROM topic_configuration WHERE topic = ?`, topic)
	if err != nil {
		return fmt.Errorf("delete topic: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete topic: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("delete topic: topic %q not found", topic)
	}
	return nil
}

// EditTopicEscalation replaces the escalation definition for one topic and severity.
func (s *Store) EditTopicEscalation(topic, severity, definition string) error {
	cfg, err := s.GetTopicConfig(topic)
	if err != nil {
		return err
	}
	if cfg == nil {
		return fmt.Errorf("edit topic escalation: topic %q not found", topic)
	}
	if cfg.Escalations == nil {
		cfg.Escalations = map[string]string{}
	}
	cfg.Escalations[severity] = definition
	if err := s.SaveTopicConfig(*cfg); err != nil {
		return fmt.Errorf("edit topic escalation: %w", err)
	}
	return nil
}

// EditTopicAckLimits replaces the ack configuration for one topic.
func (s *Store) EditTopicAckLimits(topic, ackLimits string) error {
	res, err := s.db.Exec(`UPDATE topic_configuration SET ack_limits = ? WHERE topic = ?`, ackLimits, topic)
	if err != nil {
		return fmt.Errorf("edit topic ack limits: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("edit topic ack limits: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("edit topic ack limits: topic %q not found", topic)
	}
	return nil
}

func encodeEscalations(escalations map[string]string) (string, error) {
	if escalations == nil {
		escalations = map[string]string{}
	}
	data, err := json.Marshal(escalations)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func decodeEscalations(raw string) (map[string]string, error) {
	if raw == "" {
		return map[string]string{}, nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}
