package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (k *Kind) clientOrDefault() *http.Client {
	if k.client != nil {
		return k.client
	}
	return http.DefaultClient
}

func (k *Kind) post(ctx context.Context, cfg targetSettings, payload webhookPayload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("discord publish failed")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := k.clientOrDefault().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("discord publish retryable")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		if err := waitRetryAfter(ctx, resp, raw); err != nil {
			return err
		}
		return fmt.Errorf("discord publish retryable: status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("discord publish retryable: status %d", resp.StatusCode)
	}
	return fmt.Errorf("discord publish permanent: status %d", resp.StatusCode)
}

func (k *Kind) verify(ctx context.Context, cfg targetSettings) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.WebhookURL, nil)
	if err != nil {
		return fmt.Errorf("discord verify failed")
	}
	resp, err := k.clientOrDefault().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("discord verify failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("discord verify failed: status %d", resp.StatusCode)
}

func waitRetryAfter(ctx context.Context, resp *http.Response, body []byte) error {
	delay := retryAfter(resp, body)
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryAfter(resp *http.Response, body []byte) time.Duration {
	if resp != nil {
		if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
			if seconds, err := strconv.ParseFloat(raw, 64); err == nil && seconds > 0 {
				return time.Duration(seconds * float64(time.Second))
			}
			if when, err := http.ParseTime(raw); err == nil {
				if delay := time.Until(when); delay > 0 {
					return delay
				}
			}
		}
	}
	var parsed struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.RetryAfter > 0 {
		return time.Duration(parsed.RetryAfter * float64(time.Second))
	}
	return 0
}
