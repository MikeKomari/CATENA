// Package alert sends short security alerts to one chat webhook (ADR 0013).
// The webhook URL is a secret: it is never logged.
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mikekomari/catena-audit/internal/metrics"
)

// Alert is one message. Key de-duplicates repeats; Fields are shown in order.
// Never put event contents, metadata, keys or tokens in an alert.
type Alert struct {
	Key    string
	Title  string
	Fields [][2]string
	Link   string
}

// Text renders the alert as a chat message.
func (a Alert) Text() string {
	var b strings.Builder
	b.WriteString("Catena alert: ")
	b.WriteString(a.Title)
	for _, f := range a.Fields {
		fmt.Fprintf(&b, "\n- %s: %s", f[0], f[1])
	}
	if a.Link != "" {
		b.WriteString("\n" + a.Link)
	}
	s := b.String()
	if len(s) > 1900 { // Discord's limit is 2000 characters
		s = s[:1900] + "…"
	}
	return s
}

// Sender delivers alerts. A nil Sender is valid and sends nothing.
type Sender interface {
	Send(a Alert)
}

// Send delivers a through s if s is not nil.
func Send(s Sender, a Alert) {
	if s != nil {
		s.Send(a)
	}
}

// RepeatAfter is how long the same alert key stays quiet after it was sent.
const RepeatAfter = 6 * time.Hour

// Webhook posts alerts to a Slack- or Discord-compatible incoming webhook.
type Webhook struct {
	URL     string // secret
	Client  *http.Client
	Log     *slog.Logger
	Metrics *metrics.Metrics
	Now     func() time.Time
	// Wait between attempts; tests shorten it.
	Backoff time.Duration

	mu   sync.Mutex
	last map[string]time.Time
	wg   sync.WaitGroup
}

// String hides the URL from accidental logging.
func (w *Webhook) String() string { return "alert webhook" }

func (w *Webhook) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Webhook) count(result string) {
	if w.Metrics != nil {
		w.Metrics.Alerts.WithLabelValues(result).Inc()
	}
}

// Send queues a in the background unless the same key was sent within
// RepeatAfter. It never blocks the caller.
func (w *Webhook) Send(a Alert) {
	w.mu.Lock()
	if w.last == nil {
		w.last = map[string]time.Time{}
	}
	if t, ok := w.last[a.Key]; ok && w.now().Sub(t) < RepeatAfter {
		w.mu.Unlock()
		w.count("suppressed")
		return
	}
	w.last[a.Key] = w.now()
	w.mu.Unlock()

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := w.Deliver(ctx, a); err != nil {
			w.count("failed")
			if w.Log != nil {
				w.Log.Warn("alert not delivered", "key", a.Key, "err", err.Error())
			}
			return
		}
		w.count("sent")
	}()
}

// Wait blocks until background deliveries finish (tests and shutdown).
func (w *Webhook) Wait() { w.wg.Wait() }

// Deliver posts a now, with up to three attempts. Errors never contain the URL.
func (w *Webhook) Deliver(ctx context.Context, a Alert) error {
	text := a.Text()
	body, err := json.Marshal(map[string]string{"text": text, "content": text})
	if err != nil {
		return err
	}
	client := w.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	backoff := w.Backoff
	if backoff == 0 {
		backoff = 2 * time.Second
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return lastErr
			case <-time.After(backoff):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("alert webhook: bad URL")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "catena-audit")
		resp, err := client.Do(req)
		if err != nil {
			// *url.Error includes the URL; report only the cause.
			lastErr = fmt.Errorf("alert webhook: request failed: %s", causeOnly(err))
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}
		lastErr = fmt.Errorf("alert webhook: HTTP %d", resp.StatusCode)
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return lastErr // a 4xx will not fix itself
		}
	}
	return lastErr
}

func causeOnly(err error) string {
	type unwrapper interface{ Unwrap() error }
	if u, ok := err.(unwrapper); ok && u.Unwrap() != nil {
		return u.Unwrap().Error()
	}
	return "network error"
}

// ChainBroken is the alert for a chain that failed verification. Verify and
// the checkpoint run share its key, so one break is reported once.
func ChainBroken(envID fmt.Stringer, seq int64, reason, foundBy, link string) Alert {
	return Alert{
		Key:   fmt.Sprintf("chain_broken:%s:%d", envID, seq),
		Title: "audit chain broken (possible tampering)",
		Fields: [][2]string{
			{"environment", envID.String()}, {"seq", fmt.Sprint(seq)},
			{"reason", reason}, {"found by", foundBy},
			{"next step", "runbook: Chain verification fails"},
		},
		Link: link,
	}
}
