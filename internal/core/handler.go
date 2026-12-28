package core

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	internalTopicPrefix = "klaxoffCore."
	missingTopic        = "klaxoffCore.missingTopic"
	missingTarget       = "klaxoffCore.missingTarget"
	targetUnreachable   = "klaxoffCore.targetUnreachable"
	logPruningFailed    = "klaxoffCore.logPruningFailed"
	logPruningSubject   = "logPruning"
)

// Handler is the core sink for notify and resolve notices.
type Handler struct {
	Store            storage.Storage
	Now              func() time.Time
	Logger           *slog.Logger
	Adapters         map[string]effluent.Adapter
	InfluentAdapters map[string]UserActionAdapter
	SendConcurrency  int
	adapterMu        sync.RWMutex

	SupervisionRestartBackoffInitial time.Duration
	SupervisionRestartBackoffMax     time.Duration
	SupervisionDeadAfterFailures     int

	wakeMu sync.Mutex
	wakeCh chan struct{}

	sendScheduled func(ctx context.Context, msg storage.ScheduledMessage, now time.Time) error

	failMu         sync.Mutex
	targetFailures map[string]int

	logPruneWait        func(context.Context, time.Duration) bool
	logPruneBackoffWait func(context.Context, time.Duration) bool

	pruneMu       sync.Mutex
	pruneRunning  bool
	pruneDead     bool
	pruneFailures int
	pruneLastRun  time.Time
	pruneLastErr  string
}

type pendingReport struct {
	topic    string
	severity string
	subject  string
	title    string
	body     string
}

// Submit saves the notice durably, then returns. A nil error means the
// adapter may acknowledge.
func (h *Handler) Submit(ctx context.Context, notice Notice) error {
	if err := ctx.Err(); err != nil {
		return Temporary(err)
	}
	if err := notice.Validate(); err != nil {
		return err
	}
	if notice.ReceivedAt.IsZero() {
		notice.ReceivedAt = h.now()
	}

	payload, err := json.Marshal(notice)
	if err != nil {
		return Temporary(err)
	}

	write := storage.IncomingNoticeWrite{
		Log: storage.InputLogEntry{
			ReceivedAt: notice.ReceivedAt,
			Payload:    string(payload),
		},
	}

	var reports []pendingReport
	switch notice.Type {
	case TypeNotify:
		reports, err = h.planNotify(&write, notice, payload)
		if err != nil {
			return err
		}
	case TypeResolve:
		if err := h.planResolve(&write, notice); err != nil {
			return err
		}
	}

	if err := h.Store.SaveIncomingNotice(write); err != nil {
		return Temporary(err)
	}
	h.NotifyDueWork()
	for _, report := range reports {
		h.reportInternal(ctx, notice, report)
	}
	return nil
}

func (h *Handler) planNotify(write *storage.IncomingNoticeWrite, notice Notice, payload []byte) ([]pendingReport, error) {
	open, err := h.Store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		return nil, Temporary(err)
	}
	if open != nil {
		if !continuesPastSeverityExit(*open, notice) {
			return nil, nil
		}
		rule, err := h.lookupRule(notice.Topic, notice.Severity)
		if err != nil {
			return nil, err
		}
		if rule == nil {
			return h.missingRuleReports(notice, true), nil
		}
		if rule.OneTime {
			id := open.ID
			write.CloseCase = &id
			reports, err := h.scheduleLevel(write, *rule, 0, nil, notice.ReceivedAt, contentFromNotice(notice), false)
			if err != nil {
				return nil, err
			}
			if err := h.resolutionNotices(write, *open, notice.ReceivedAt); err != nil {
				return nil, err
			}
			return reports, nil
		}

		next := severityAfterRepeat(*open, notice)
		if next != open.Severity {
			nextRule := rule
			if next != notice.Severity {
				nextRule, err = h.lookupRule(notice.Topic, next)
				if err != nil {
					return nil, err
				}
				if nextRule == nil {
					return h.missingRuleReports(notice, true), nil
				}
			}
			place, err := h.placeOnSchedule(notice.Topic, next, open.StartedAt, notice.ReceivedAt)
			if err != nil {
				return nil, err
			}
			updated := *open
			updated.Severity = next
			updated.Topic = notice.Topic
			updated.NoticeID = notice.ID
			updated.Time = notice.Time
			updated.ReceivedAt = notice.ReceivedAt
			updated.Title = notice.Data.Title
			updated.Body = notice.Data.Body
			applyPlacement(&updated, place)
			write.UpdateCase = &updated
			id := open.ID
			write.ClearScheduledForCase = &id
			if SeverityRank(next) > SeverityRank(open.Severity) {
				write.ClearAcksForCase = &id
			}
			reports, err := h.scheduleLevel(write, *nextRule, place.Level, &id, notice.ReceivedAt, contentFromNotice(notice), false)
			if err != nil {
				return nil, err
			}
			return reports, nil
		}
		return nil, nil
	}

	rule, err := h.lookupRule(notice.Topic, notice.Severity)
	if err != nil {
		return nil, err
	}
	if rule == nil {
		return h.missingRuleReports(notice, false), nil
	}

	if rule.OneTime {
		reports, err := h.scheduleLevel(write, *rule, 0, nil, notice.ReceivedAt, contentFromNotice(notice), true)
		if err != nil {
			return nil, err
		}
		return reports, nil
	}

	place, err := h.placeOnSchedule(notice.Topic, notice.Severity, notice.ReceivedAt, notice.ReceivedAt)
	if err != nil {
		return nil, err
	}
	opened := caseFromNotice(notice)
	opened.StartedAt = notice.ReceivedAt
	applyPlacement(opened, place)
	write.OpenCase = opened
	reports, err := h.scheduleLevel(write, *rule, place.Level, nil, notice.ReceivedAt, contentFromNotice(notice), false)
	if err != nil {
		return nil, err
	}
	return reports, nil
}

func (h *Handler) planResolve(write *storage.IncomingNoticeWrite, notice Notice) error {
	open, err := h.Store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		return Temporary(err)
	}
	if open == nil {
		return nil
	}
	return h.closeCase(write, *open, notice.ReceivedAt, notice.Source, notice.Subject)
}

func (h *Handler) closeCase(write *storage.IncomingNoticeWrite, open storage.Case, dueAt time.Time, source, subject string) error {
	rule, err := h.lookupRule(open.Topic, open.Severity)
	if err != nil {
		return err
	}
	if rule == nil {
		h.log().Info("ignoring resolve after topic config is gone", "source", source, "subject", subject, "topic", open.Topic, "severity", open.Severity)
		return nil
	}
	id := open.ID
	write.CloseCase = &id
	return h.resolutionNotices(write, open, dueAt)
}

func (h *Handler) lookupRule(topic, severity string) (*storage.RoutingRule, error) {
	rule, err := h.Store.GetRoutingRule(topic, severity)
	if err != nil {
		return nil, Temporary(err)
	}
	return rule, nil
}

func (h *Handler) missingRuleReports(notice Notice, keepOpenCase bool) []pendingReport {
	if isInternalTopic(notice.Topic) {
		h.log().Warn("internal topic has no matching route", "topic", notice.Topic, "severity", notice.Severity, "id", notice.ID)
		return nil
	}
	h.log().Warn("missing topic or severity configuration", "topic", notice.Topic, "severity", notice.Severity, "id", notice.ID, "keep_open_case", keepOpenCase)
	return []pendingReport{{
		topic:    missingTopic,
		severity: SeverityWarning,
		subject:  notice.Topic + "/" + notice.Severity,
		title:    "missing topic configuration",
		body:     "no routing rule for " + notice.Topic + " " + notice.Severity,
	}}
}

func (h *Handler) scheduleLevel(write *storage.IncomingNoticeWrite, rule storage.RoutingRule, levelNum int, caseID *int64, dueAt time.Time, content storage.DeliveryContent, oneTime bool) ([]pendingReport, error) {
	level := levelByNumber(rule, levelNum)
	targets := level.Targets
	var reports []pendingReport
	for _, target := range targets {
		dead, err := h.targetIsDead(target.Adapter, target.Target)
		if err != nil {
			return nil, err
		}
		if dead {
			continue
		}
		published, err := h.Store.GetTarget(target.Adapter, target.Target)
		if err != nil {
			return nil, Temporary(err)
		}
		if published == nil {
			reports = append(reports, pendingReport{
				topic:    missingTarget,
				severity: SeverityWarning,
				subject:  target.Adapter + "/" + target.Target,
				title:    "missing effluent target",
				body:     "adapter " + target.Adapter + " has not published target " + target.Target,
			})
		}
		muted, err := h.targetMuted(target, dueAt)
		if err != nil {
			return nil, err
		}
		acked := false
		if caseID != nil && (write.ClearAcksForCase == nil || *write.ClearAcksForCase != *caseID) {
			acked, err = h.targetAcked(*caseID, target.Adapter, target.Target, level.AckTimeoutSeconds, dueAt)
			if err != nil {
				return nil, err
			}
		}
		if muted || acked {
			if !oneTime && target.RepeatSeconds != nil && *target.RepeatSeconds > 0 {
				write.Scheduled = append(write.Scheduled, storage.ScheduledMessage{
					CaseID:          caseID,
					DueAt:           dueAt.Add(time.Duration(*target.RepeatSeconds) * time.Second),
					Adapter:         target.Adapter,
					Target:          target.Target,
					DeliveryContent: content,
				})
			}
			continue
		}
		msg := storage.ScheduledMessage{
			CaseID:          caseID,
			DueAt:           dueAt,
			Adapter:         target.Adapter,
			Target:          target.Target,
			DeliveryContent: content,
		}
		kept, held, err := h.applyConsolidation(msg, consolidationRule(level, target, published), dueAt)
		if err != nil {
			return nil, err
		}
		if held != nil {
			write.Held = append(write.Held, *held)
			continue
		}
		write.Scheduled = append(write.Scheduled, kept)
		_ = oneTime // one-time routes share this structure and do not consult repeat intervals
	}
	return reports, nil
}

func levelByNumber(rule storage.RoutingRule, level int) storage.EscalationLevel {
	for _, item := range rule.Levels {
		if item.Level == level {
			return item
		}
	}
	if len(rule.Levels) > 0 {
		return rule.Levels[0]
	}
	return storage.EscalationLevel{Level: level}
}

func levelTargets(rule storage.RoutingRule, level int) []storage.LevelTarget {
	for _, item := range rule.Levels {
		if item.Level == level {
			return item.Targets
		}
	}
	if len(rule.Levels) > 0 {
		return rule.Levels[0].Targets
	}
	return nil
}

func (h *Handler) reportInternal(ctx context.Context, original Notice, report pendingReport) {
	notice := Notice{
		ID:       original.ID + "-" + report.topic,
		Source:   CoreFailureSource,
		Type:     TypeNotify,
		Subject:  report.subject,
		Time:     h.now(),
		Topic:    report.topic,
		Severity: report.severity,
		Data: NoticeData{
			Title: report.title,
			Body:  report.body,
		},
	}
	if err := h.Submit(ctx, notice); err != nil {
		h.log().Error("internal notice failed", "topic", report.topic, "err", err)
	}
}

func isInternalTopic(topic string) bool {
	return topic == "klaxoffCore" || strings.HasPrefix(topic, internalTopicPrefix)
}

func (h *Handler) log() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}

// continuesPastSeverityExit reports whether an open-case notify should keep
// going after the unflagged lower-or-equal early exit. Notify time is not used.
func continuesPastSeverityExit(open storage.Case, notice Notice) bool {
	if SeverityRank(notice.Severity) > SeverityRank(open.Severity) {
		return true
	}
	return notice.SeverityDecrease
}

// severityAfterRepeat returns the case severity after a repeat that continued
// past the early exit. A higher severity always raises. A flagged notify
// lowers only when its severity is actually lower.
func severityAfterRepeat(open storage.Case, notice Notice) string {
	in := SeverityRank(notice.Severity)
	cur := SeverityRank(open.Severity)
	if in > cur {
		return notice.Severity
	}
	if notice.SeverityDecrease && in < cur {
		return notice.Severity
	}
	return open.Severity
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}
