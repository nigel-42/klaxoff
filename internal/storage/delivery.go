package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const deliveryColumns = `notice_id, source, subject, topic, severity, "time", received_at, title, body, kind, digest`

func normalizeDelivery(content *DeliveryContent, resolutionNotice bool) {
	if content.Kind == "" {
		if resolutionNotice {
			content.Kind = KindResolutionNotice
		} else {
			content.Kind = KindNotice
		}
	}
}

func encodeDigest(items []DigestItem) (any, error) {
	if len(items) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("encode digest: %w", err)
	}
	return string(data), nil
}

func decodeDigest(raw sql.NullString) ([]DigestItem, error) {
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	var items []DigestItem
	if err := json.Unmarshal([]byte(raw.String), &items); err != nil {
		return nil, fmt.Errorf("decode digest: %w", err)
	}
	return items, nil
}

func scanOptionalTime(raw sql.NullString) (time.Time, error) {
	if !raw.Valid || raw.String == "" {
		return time.Time{}, nil
	}
	return parseTime(raw.String)
}

func scanDelivery(noticeID, source, subject, topic, severity *string, noticeTime, receivedAt sql.NullString, title, body, kind *string, digest sql.NullString) (DeliveryContent, error) {
	content := DeliveryContent{
		NoticeID: *noticeID,
		Source:   *source,
		Subject:  *subject,
		Topic:    *topic,
		Severity: *severity,
		Title:    *title,
		Body:     *body,
		Kind:     *kind,
	}
	t, err := scanOptionalTime(noticeTime)
	if err != nil {
		return DeliveryContent{}, err
	}
	content.Time = t
	received, err := scanOptionalTime(receivedAt)
	if err != nil {
		return DeliveryContent{}, err
	}
	content.ReceivedAt = received
	items, err := decodeDigest(digest)
	if err != nil {
		return DeliveryContent{}, err
	}
	content.Digest = items
	if content.Kind == "" {
		content.Kind = KindNotice
	}
	return content, nil
}

func deliveryArgs(content DeliveryContent) ([]any, error) {
	digest, err := encodeDigest(content.Digest)
	if err != nil {
		return nil, err
	}
	return []any{
		content.NoticeID,
		content.Source,
		content.Subject,
		content.Topic,
		content.Severity,
		formatTime(content.Time),
		formatTime(content.ReceivedAt),
		content.Title,
		content.Body,
		content.Kind,
		digest,
	}, nil
}
