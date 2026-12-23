package core

import (
	"encoding/json"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func caseFromNotice(notice Notice) *storage.Case {
	return &storage.Case{
		Source:     notice.Source,
		Subject:    notice.Subject,
		Topic:      notice.Topic,
		Severity:   notice.Severity,
		NoticeID:   notice.ID,
		Time:       notice.Time,
		ReceivedAt: notice.ReceivedAt,
		Title:      notice.Data.Title,
		Body:       notice.Data.Body,
	}
}

func contentFromNotice(notice Notice) storage.DeliveryContent {
	return storage.DeliveryContent{
		NoticeID:   notice.ID,
		Source:     notice.Source,
		Subject:    notice.Subject,
		Topic:      notice.Topic,
		Severity:   notice.Severity,
		Time:       notice.Time,
		ReceivedAt: notice.ReceivedAt,
		Title:      notice.Data.Title,
		Body:       notice.Data.Body,
		Kind:       storage.KindNotice,
	}
}

func contentFromCase(open storage.Case) storage.DeliveryContent {
	return storage.DeliveryContent{
		NoticeID:   open.NoticeID,
		Source:     open.Source,
		Subject:    open.Subject,
		Topic:      open.Topic,
		Severity:   open.Severity,
		Time:       open.Time,
		ReceivedAt: open.ReceivedAt,
		Title:      open.Title,
		Body:       open.Body,
		Kind:       storage.KindNotice,
	}
}

func contentForCase(open storage.Case, pending []storage.ScheduledMessage) storage.DeliveryContent {
	for _, msg := range pending {
		if msg.NoticeID != "" || msg.Title != "" || msg.Body != "" {
			return msg.DeliveryContent
		}
	}
	return contentFromCase(open)
}

func payloadFromContent(content storage.DeliveryContent) string {
	if content.Kind == storage.KindDigest {
		data, err := json.Marshal(content.Digest)
		if err != nil {
			return ""
		}
		return string(data)
	}
	if content.Body == "" && content.NoticeID == "" {
		return content.Title
	}
	data, err := json.Marshal(map[string]any{
		"id":          content.NoticeID,
		"source":      content.Source,
		"subject":     content.Subject,
		"topic":       content.Topic,
		"severity":    content.Severity,
		"time":        content.Time,
		"received_at": content.ReceivedAt,
		"title":       content.Title,
		"body":        content.Body,
		"kind":        content.Kind,
	})
	if err != nil {
		return content.Title
	}
	return string(data)
}
