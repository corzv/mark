// Package alert sends security notifications through a channel independent of
// WhatsApp (ntfy push), so a compromised WhatsApp can't hide what Mark does.
package alert

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Notifier posts alerts to an ntfy topic URL (e.g. https://ntfy.sh/<secret-topic>).
type Notifier struct {
	url    string
	log    *slog.Logger
	client *http.Client
}

// New returns a notifier; with an empty url alerts are only logged.
func New(url string, log *slog.Logger) *Notifier {
	return &Notifier{url: url, log: log, client: &http.Client{Timeout: 10 * time.Second}}
}

// Enabled reports whether alerts leave the machine.
func (n *Notifier) Enabled() bool { return n.url != "" }

// Send delivers an alert asynchronously. high marks it urgent on the phone.
func (n *Notifier) Send(title, body string, high bool) {
	n.log.Warn("alert", "title", title, "body", body)
	if n.url == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, strings.NewReader(body))
		if err != nil {
			n.log.Error("alert request", "err", err)
			return
		}
		req.Header.Set("Title", title)
		req.Header.Set("Tags", "robot")
		if high {
			req.Header.Set("Priority", "high")
		}
		resp, err := n.client.Do(req)
		if err != nil {
			n.log.Error("alert send", "err", err)
			return
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			n.log.Error("alert send", "status", resp.Status)
		}
	}()
}
