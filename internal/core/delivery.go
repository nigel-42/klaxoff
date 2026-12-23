package core

import (
	"github.com/nigel-42/klaxoff/internal/effluent"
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

func deliveryFromOutbox(entry storage.OutboxEntry) effluent.Delivery {
	digest := make([]effluent.DigestItem, 0, len(entry.Digest))
	for _, item := range entry.Digest {
		digest = append(digest, effluent.DigestItem{
			ID:               item.NoticeID,
			Source:           item.Source,
			Subject:          item.Subject,
			Topic:            item.Topic,
			Severity:         item.Severity,
			Time:             item.Time,
			ReceivedAt:       item.ReceivedAt,
			Title:            item.Title,
			Body:             item.Body,
			ResolutionNotice: item.ResolutionNotice,
			Times:            item.Times,
		})
	}
	return effluent.Delivery{
		ID:               entry.NoticeID,
		Source:           entry.Source,
		Subject:          entry.Subject,
		Topic:            entry.Topic,
		Severity:         entry.Severity,
		Time:             entry.Time,
		ReceivedAt:       entry.ReceivedAt,
		Title:            entry.Title,
		Body:             entry.Body,
		OutboxID:         entry.ID,
		Adapter:          entry.Adapter,
		Target:           entry.Target,
		CaseID:           entry.CaseID,
		ResolutionNotice: entry.ResolutionNotice,
		Kind:             entry.Kind,
		Digest:           digest,
	}
}
