package core

import (
	"fmt"
	"sync/atomic"
	"time"
)

const (
	// CoreFailureSource is the source used for Klaxoff's own adapter notices.
	CoreFailureSource = "klaxoffcore"
	// DirectionInfluent is the influent half of a core failure topic.
	DirectionInfluent = "influent"
	// DirectionEffluent is the effluent half of a core failure topic.
	DirectionEffluent = "effluent"
	// SeverityWarning is used when an adapter fails at runtime.
	SeverityWarning = "warning"
	// SeverityCritical is used when an adapter is declared dead.
	SeverityCritical = "critical"
)

var coreNoticeSeq atomic.Uint64

// AdapterFailureTopic is klaxoffcore.<direction>.<adapterName>.
func AdapterFailureTopic(direction, adapterName string) string {
	return CoreFailureSource + "." + direction + "." + adapterName
}

// AdapterFailureSubject is a stable subject for one adapter, such as
// influent/http.
func AdapterFailureSubject(direction, adapterName string) string {
	return direction + "/" + adapterName
}

// AdapterFailureNotice builds a notify for an adapter runtime failure or
// dead declaration. Effluent adapters can later use DirectionEffluent.
func AdapterFailureNotice(direction, adapterName, severity, title, body string) Notice {
	return Notice{
		ID:       nextCoreNoticeID(direction, adapterName),
		Source:   CoreFailureSource,
		Type:     TypeNotify,
		Subject:  AdapterFailureSubject(direction, adapterName),
		Time:     time.Now().UTC(),
		Topic:    AdapterFailureTopic(direction, adapterName),
		Severity: severity,
		Data: NoticeData{
			Title: title,
			Body:  body,
		},
	}
}

// AdapterRecoveryNotice builds a resolve for an adapter that recovered after
// an open failure.
func AdapterRecoveryNotice(direction, adapterName string) Notice {
	return Notice{
		ID:      nextCoreNoticeID(direction, adapterName),
		Source:  CoreFailureSource,
		Type:    TypeResolve,
		Subject: AdapterFailureSubject(direction, adapterName),
		Time:    time.Now().UTC(),
	}
}

func nextCoreNoticeID(direction, adapterName string) string {
	n := coreNoticeSeq.Add(1)
	return fmt.Sprintf("%s-%s-%s-%d-%d", CoreFailureSource, direction, adapterName, time.Now().UTC().UnixNano(), n)
}
