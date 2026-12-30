package smtp

import (
	"context"
	"fmt"
	"mime"
	"net/smtp"
	"strings"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func (k *Kind) Send(ctx context.Context, target kind.Row, delivery any) error {
	d, ok := delivery.(effluent.Delivery)
	if !ok {
		return fmt.Errorf("smtp delivery type")
	}
	cfg, err := k.current()
	if err != nil {
		return err
	}
	row := targetSettings{}
	_ = kind.DecodeMap(&row, shared.MergeMaps(target.Settings, target.Secrets))
	if errs := validateTarget(&row); len(errs) > 0 {
		return fmt.Errorf("smtp target invalid")
	}
	mail := k.render(k.lookupLevel, row, d)
	return k.deliver(ctx, cfg, row, mail)
}

func (k *Kind) lookupLevel(delivery effluent.Delivery) *int {
	store, _ := k.store()
	if delivery.CaseID == nil || store == nil {
		return nil
	}
	open, err := store.GetCase(*delivery.CaseID)
	if err != nil || open == nil {
		return nil
	}
	level := open.EscalationLevel
	return &level
}

func (k *Kind) store() (storage.Storage, bool) {
	return k.db, k.db != nil
}

func (k *Kind) deliver(ctx context.Context, cfg kindSettings, row targetSettings, mail renderedMail) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	client, err := k.connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	from := cfg.FromAddress
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("smtp send retryable")
	}
	for _, rcpt := range row.To {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtp send retryable")
		}
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp send retryable")
	}
	if _, err := writer.Write([]byte(formatMessage(cfg, row, mail))); err != nil {
		_ = writer.Close()
		return fmt.Errorf("smtp send retryable")
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("smtp send retryable")
	}
	return client.Quit()
}

func formatMessage(cfg kindSettings, row targetSettings, mail renderedMail) string {
	boundary := "klaxoff-boundary"
	from := cfg.FromAddress
	if cfg.FromName != "" {
		from = mime.QEncoding.Encode("utf-8", sanitizeHeader(cfg.FromName)) + " <" + cfg.FromAddress + ">"
	}
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + strings.Join(row.To, ", ") + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", mail.Subject) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=" + boundary + "\r\n\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n")
	b.WriteString(mail.Text + "\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/html; charset=utf-8\r\n\r\n")
	b.WriteString("<html><body>" + mail.HTML + "</body></html>\r\n")
	b.WriteString("--" + boundary + "--\r\n")
	return b.String()
}

func (k *Kind) sendTest(ctx context.Context, row kind.Row) error {
	return k.Send(ctx, row, effluent.Delivery{
		Title: "Klaxoff test", Body: "This is a test message", Subject: "test",
		Source: "klaxoff", Topic: "klaxoff.test", Severity: "info", Target: row.Name, Adapter: "smtp",
	})
}

var _ = smtp.PlainAuth
