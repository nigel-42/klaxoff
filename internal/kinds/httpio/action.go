package httpio

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/nigel-42/klaxoff/internal/core"
)

const (
	ActionKindAck     = core.ActionKindAck
	ActionKindResolve = core.ActionKindResolve
)

type ActionSink interface {
	SubmitAction(ctx context.Context, action core.UserAction) error
}

func HandleActionConfirm(w http.ResponseWriter, r *http.Request, kind string) {
	token := r.PathValue("token")
	if strings.TrimSpace(token) == "" {
		http.Error(w, "invalid action token", http.StatusBadRequest)
		return
	}
	actionPath := "/v1/" + kind + "/" + html.EscapeString(token)
	if actor := strings.TrimSpace(r.URL.Query().Get("actor")); actor != "" {
		actionPath += "?actor=" + html.EscapeString(actor)
	}
	label := "Acknowledge"
	if kind == ActionKindResolve {
		label = "Resolve"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><body><form method="POST" action="%s"><button type="submit">%s</button></form></body></html>`, actionPath, label)
}

func HandleActionPOST(w http.ResponseWriter, r *http.Request, sink ActionSink, kind string) {
	if sink == nil {
		http.Error(w, "temporary failure", http.StatusServiceUnavailable)
		return
	}
	token := r.PathValue("token")
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = strings.TrimSpace(r.URL.Query().Get("actor"))
	}
	err := sink.SubmitAction(r.Context(), core.UserAction{Kind: kind, Token: token, Actor: actor})
	if err == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		return
	}
	if core.IsInvalidActionToken(err) {
		http.Error(w, "invalid action token", http.StatusNotFound)
		return
	}
	if core.IsCaseAlreadyClosed(err) {
		http.Error(w, "case already closed", http.StatusConflict)
		return
	}
	if core.IsInvalid(err) {
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	http.Error(w, "temporary failure", http.StatusServiceUnavailable)
}
