package httpio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
)

const maxNoticeBody = 1 << 20

type NoticeSink interface {
	Submit(ctx context.Context, notice core.Notice) error
}

type httpNoticeJSON struct {
	ID               string          `json:"id"`
	Source           string          `json:"source"`
	Type             string          `json:"type"`
	Subject          string          `json:"subject"`
	Time             time.Time       `json:"time"`
	Topic            string          `json:"topic"`
	Severity         string          `json:"severity"`
	SeverityDecrease bool            `json:"severitydecrease"`
	Title            string          `json:"title"`
	Body             string          `json:"body"`
	Data             core.NoticeData `json:"data"`
}

func HandleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func HandleNoticePOST(w http.ResponseWriter, r *http.Request, sink NoticeSink, keys HTTPRuntimeConfig) {
	defer func() {
		if recover() != nil {
			http.Error(w, "temporary failure", http.StatusServiceUnavailable)
		}
	}()

	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxNoticeBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}

	notice, err := decodeNoticeJSON(body)
	if err != nil {
		if !keyMatchesAny(keys, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}

	matched, allowed := matchAPIKey(keys, token, notice.Source)
	if !matched {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := notice.Validate(); err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if err := sink.Submit(r.Context(), notice); err != nil {
		if core.IsInvalid(err) {
			http.Error(w, "invalid notice", http.StatusBadRequest)
			return
		}
		if core.IsTemporary(err) {
			http.Error(w, "temporary failure", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "temporary failure", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"status":"accepted"}`))
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return "", false
	}
	return token, true
}

func decodeNoticeJSON(body []byte) (core.Notice, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var raw httpNoticeJSON
	if err := dec.Decode(&raw); err != nil {
		return core.Notice{}, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return core.Notice{}, fmt.Errorf("invalid notice json")
	}
	data := raw.Data
	if data.Title == "" {
		data.Title = raw.Title
	}
	if data.Body == "" {
		data.Body = raw.Body
	}
	return core.Notice{
		ID:               raw.ID,
		Source:           raw.Source,
		Type:             raw.Type,
		Subject:          raw.Subject,
		Time:             raw.Time,
		Topic:            raw.Topic,
		Severity:         raw.Severity,
		SeverityDecrease: raw.SeverityDecrease,
		Data:             data,
	}, nil
}

func keyMatchesAny(keys HTTPRuntimeConfig, token string) bool {
	matched := false
	for _, entry := range keys.Keys {
		if apiKeyMatches(entry, token) {
			matched = true
		}
	}
	return matched
}

func matchAPIKey(keys HTTPRuntimeConfig, token, source string) (bool, bool) {
	matched := false
	allowed := false
	for _, entry := range keys.Keys {
		if apiKeyMatches(entry, token) {
			matched = true
			if sourceAllowed(entry, source) {
				allowed = true
			}
		}
	}
	return matched, allowed
}
