package slog

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	defaultSlogFileLimit   = 32 << 10
	slogRecordSeparator    = "\n"
	slogDigestMessageBreak = "\n\n"
)

func formatSlogDelivery(delivery effluent.Delivery, format string) (string, error) {
	if delivery.Kind == storage.KindDigest || len(delivery.Digest) > 0 {
		return formatSlogDigest(delivery, format)
	}
	msg, err := formatSlogMessage(delivery.ID, delivery.Source, delivery.Subject, delivery.Topic, delivery.Severity, delivery.Time, delivery.ReceivedAt, delivery.Title, delivery.Body, delivery.ResolutionNotice, format)
	if err != nil {
		return "", err
	}
	return appendSlogActions(msg, delivery.AckActions, delivery.ResolveActions, format)
}

func formatSlogDigest(delivery effluent.Delivery, format string) (string, error) {
	parts := make([]string, 0, len(delivery.Digest))
	for _, item := range delivery.Digest {
		part, err := formatSlogMessage(item.ID, item.Source, item.Subject, item.Topic, item.Severity, item.Time, item.ReceivedAt, item.Title, item.Body, item.ResolutionNotice, format)
		if err != nil {
			return "", err
		}
		if len(item.Times) > 0 && format == "text" {
			stamps := make([]string, 0, len(item.Times))
			for _, ts := range item.Times {
				stamps = append(stamps, ts.UTC().Format(time.RFC3339Nano))
			}
			part += " times=" + strings.Join(stamps, ",")
		}
		part, err = appendSlogActions(part, item.AckActions, item.ResolveActions, format)
		if err != nil {
			return "", err
		}
		parts = append(parts, part)
	}
	if format == "json" {
		payload := map[string]any{
			"kind":     storage.KindDigest,
			"adapter":  delivery.Adapter,
			"target":   delivery.Target,
			"messages": delivery.Digest,
		}
		if len(delivery.AckActions) > 0 {
			payload["ack_actions"] = delivery.AckActions
		}
		if len(delivery.ResolveActions) > 0 {
			payload["resolve_actions"] = delivery.ResolveActions
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	return strings.Join(parts, slogDigestMessageBreak), nil
}

func formatSlogMessage(id, source, subject, topic, severity string, when, received time.Time, title, body string, resolution bool, format string) (string, error) {
	if format == "json" {
		payload := map[string]any{
			"id":                id,
			"source":            source,
			"subject":           subject,
			"topic":             topic,
			"severity":          severity,
			"title":             title,
			"body":              body,
			"resolution_notice": resolution,
		}
		if !when.IsZero() {
			payload["time"] = when.UTC().Format(time.RFC3339Nano)
		}
		if !received.IsZero() {
			payload["received_at"] = received.UTC().Format(time.RFC3339Nano)
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	var b strings.Builder
	if resolution {
		b.WriteString("resolution")
	} else {
		b.WriteString("notice")
	}
	if id != "" {
		b.WriteString(" id=")
		b.WriteString(id)
	}
	if source != "" {
		b.WriteString(" source=")
		b.WriteString(source)
	}
	if subject != "" {
		b.WriteString(" subject=")
		b.WriteString(subject)
	}
	if topic != "" {
		b.WriteString(" topic=")
		b.WriteString(topic)
	}
	if severity != "" {
		b.WriteString(" severity=")
		b.WriteString(severity)
	}
	if title != "" {
		b.WriteString(" title=")
		b.WriteString(title)
	}
	if body != "" {
		b.WriteString(" body=")
		b.WriteString(body)
	}
	return b.String(), nil
}

func appendSlogActions(record string, acks, resolves []string, format string) (string, error) {
	if len(acks) == 0 && len(resolves) == 0 {
		return record, nil
	}
	if format == "json" {
		var payload map[string]any
		if err := json.Unmarshal([]byte(record), &payload); err != nil {
			return "", err
		}
		if len(acks) > 0 {
			payload["ack_actions"] = acks
		}
		if len(resolves) > 0 {
			payload["resolve_actions"] = resolves
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	var b strings.Builder
	b.WriteString(record)
	for _, action := range acks {
		b.WriteString(" ack=")
		b.WriteString(action)
	}
	for _, action := range resolves {
		b.WriteString(" resolve=")
		b.WriteString(action)
	}
	return b.String(), nil
}

func writeRecord(files map[string]*sync.Mutex, output, format string, limit int, record string) error {
	line := record + slogRecordSeparator
	switch output {
	case "stdout":
		return writeFull(os.Stdout, line)
	case "stderr":
		return writeFull(os.Stderr, line)
	default:
		lock := fileLock(files, output)
		lock.Lock()
		defer lock.Unlock()
		f, err := os.OpenFile(output, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		if err := writeFull(f, line); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return pruneSlogFile(output, limit)
	}
}

func fileLock(files map[string]*sync.Mutex, path string) *sync.Mutex {
	lock, ok := files[path]
	if !ok {
		lock = &sync.Mutex{}
		files[path] = lock
	}
	return lock
}

func writeFull(w io.Writer, data string) error {
	n, err := io.WriteString(w, data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return fmt.Errorf("short write: wrote %d of %d bytes", n, len(data))
	}
	return nil
}

func pruneSlogFile(path string, limit int) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(data) <= limit {
		return nil
	}
	records := splitSlogRecords(data)
	if len(records) == 0 {
		return nil
	}
	if len(records[len(records)-1]) > limit {
		return os.WriteFile(path, records[len(records)-1], 0o644)
	}
	kept := records
	for len(kept) > 1 && recordsSize(kept) > limit {
		kept = kept[1:]
	}
	return os.WriteFile(path, joinSlogRecords(kept), 0o644)
}

func splitSlogRecords(data []byte) [][]byte {
	if len(data) == 0 {
		return nil
	}
	parts := strings.SplitAfter(string(data), slogRecordSeparator)
	var records [][]byte
	for _, part := range parts {
		if part == "" {
			continue
		}
		records = append(records, []byte(part))
	}
	return records
}

func recordsSize(records [][]byte) int {
	n := 0
	for _, record := range records {
		n += len(record)
	}
	return n
}

func joinSlogRecords(records [][]byte) []byte {
	var out []byte
	for _, record := range records {
		out = append(out, record...)
	}
	return out
}
