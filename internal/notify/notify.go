// Package notify tells the Owner about things: Web Push to the Owner app,
// and email reminders.
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/bpfel/passcard/internal/config"
	"github.com/bpfel/passcard/internal/mail"
	"github.com/bpfel/passcard/internal/store"
)

// Notifier sends notifications to the Owner.
type Notifier struct {
	store   *store.Store
	cfg     *config.Config
	mail    mail.Sender
	log     *slog.Logger
	public  string
	private string
	// Sent records payloads in tests instead of sending.
	Sent []Payload
	Test bool
}

// Payload is what the service worker shows.
type Payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// New loads or creates the VAPID key pair.
func New(ctx context.Context, st *store.Store, cfg *config.Config, m mail.Sender, log *slog.Logger) (*Notifier, error) {
	n := &Notifier{store: st, cfg: cfg, mail: m, log: log}
	pub, err := st.Setting(ctx, "vapid_public")
	if err != nil {
		return nil, err
	}
	priv, err := st.Setting(ctx, "vapid_private")
	if err != nil {
		return nil, err
	}
	if pub == nil || priv == nil {
		p, q, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		priv, pub = []byte(p), []byte(q)
		if err := st.SetSetting(ctx, "vapid_private", priv); err != nil {
			return nil, err
		}
		if err := st.SetSetting(ctx, "vapid_public", pub); err != nil {
			return nil, err
		}
	}
	n.public, n.private = string(pub), string(priv)
	return n, nil
}

// PublicKey is the VAPID key browsers subscribe with.
func (n *Notifier) PublicKey() string { return n.public }

// Push sends p to every subscribed Owner device. Failures are logged, never
// returned: a notification must not break the visitor's request.
func (n *Notifier) Push(ctx context.Context, p Payload) {
	if n.Test {
		n.Sent = append(n.Sent, p)
		return
	}
	subs, err := n.store.PushSubscriptions(ctx)
	if err != nil {
		n.log.Error("push subscriptions", "err", err)
		return
	}
	body, _ := json.Marshal(p)
	subscriber := "mailto:noreply@" + n.cfg.BaseURL.Hostname()
	if n.cfg.Secure() {
		subscriber = n.cfg.Origin()
	}
	for _, s := range subs {
		go func(s store.PushSubscription) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			resp, err := webpush.SendNotificationWithContext(ctx, body, &webpush.Subscription{
				Endpoint: s.Endpoint, Keys: webpush.Keys{P256dh: s.P256dh, Auth: s.Auth},
			}, &webpush.Options{Subscriber: subscriber, VAPIDPublicKey: n.public, VAPIDPrivateKey: n.private, TTL: 24 * 3600, Urgency: webpush.UrgencyHigh})
			if err != nil {
				n.log.Warn("push failed", "err", err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound {
				_ = n.store.DeletePushSubscription(ctx, s.Endpoint) // unsubscribed or reinstalled
			} else if resp.StatusCode >= 400 {
				n.log.Warn("push rejected", "status", resp.StatusCode)
			}
		}(s)
	}
}

// ForwardAlertDevices is the device count at which a Pass looks forwarded.
const ForwardAlertDevices = 4

// ReturnGap is how long an application Pass must have been quiet before a
// new visit is worth a notification.
const ReturnGap = 12 * time.Hour

// PassOpened notifies whenever a Pass is opened on a new device. where says
// which one, such as "Safari on iPhone, Zürich".
func (n *Notifier) PassOpened(ctx context.Context, v *store.Visit, where string) {
	url := fmt.Sprintf("/owner/passes/%d", v.Pass.ID)
	switch {
	case v.FirstUse:
		n.Push(ctx, Payload{Title: "Pass opened", Body: v.Pass.DisplayLabel() + " opened their Pass: " + where + ".", URL: url})
	case v.NewDevice == ForwardAlertDevices:
		n.Push(ctx, Payload{Title: "Pass on a 4th device", Body: v.Pass.DisplayLabel() + "'s Pass was forwarded, perhaps to colleagues: " + where + ".", URL: url})
	case v.Pass.Kind == store.KindApplication && !v.PrevUsed.IsZero() && v.Pass.LastUsedAt.Sub(v.PrevUsed) >= ReturnGap:
		n.PassReturned(ctx, v.Pass)
	default:
		n.Push(ctx, Payload{Title: "Pass on a new device", Body: fmt.Sprintf("%s, device %d: %s.", v.Pass.DisplayLabel(), v.NewDevice, where), URL: url})
	}
}

// OwnerSignedIn tells the Owner's devices that someone signed in to the Owner app.
func (n *Notifier) OwnerSignedIn(ctx context.Context, where string) {
	n.Push(ctx, Payload{Title: "Sign-in to the Owner app", Body: where + ". Not you? Remove the passkey.", URL: "/owner/passkeys"})
}

// PasskeyAdded tells the Owner's devices about a new way in.
func (n *Notifier) PasskeyAdded(ctx context.Context, where string) {
	n.Push(ctx, Payload{Title: "New passkey", Body: where + ". Not you? Remove it.", URL: "/owner/passkeys"})
}

// RecoveryUsed is the last notification before recovery signs every device out.
// It also goes by email, which still reaches the Owner after the devices are
// forgotten.
func (n *Notifier) RecoveryUsed(ctx context.Context, where string) {
	n.Push(ctx, Payload{Title: "Recovery code used", Body: where + ". Every device is signed out.", URL: "/owner/"})
	if n.cfg.OwnerEmail == "" || !n.mail.Enabled() {
		return
	}
	body := "A recovery code was used for the Owner app of " + n.cfg.BaseURL.Host + ".\n" + where +
		".\n\nEvery device is signed out, and the earlier passkeys stop working once a new one is created.\n" +
		"Not you? Someone has one of your printed recovery codes and can take over the Owner app. Stop the site on the server until you have dealt with it.\n"
	if err := n.mail.Send(ctx, mail.Message{To: n.cfg.OwnerEmail, Subject: "Recovery code used", Body: body}); err != nil {
		n.log.Error("recovery mail", "err", err)
	}
}

// PassReturned tells the Owner an application Pass is being looked at again.
func (n *Notifier) PassReturned(ctx context.Context, p *store.Pass) {
	n.Push(ctx, Payload{Title: "Application reopened", Body: p.DisplayLabel() + " is looking at your Card again.", URL: fmt.Sprintf("/owner/passes/%d", p.ID)})
}

// RequestVerified tells the Owner about a new Access Request.
func (n *Notifier) RequestVerified(ctx context.Context, r *store.Request) {
	who := r.Name
	if r.Company != "" {
		who += " (" + r.Company + ")"
	}
	n.Push(ctx, Payload{Title: "Access Request", Body: who + ": " + r.Reason, URL: fmt.Sprintf("/owner/inbox/requests/%d", r.ID)})
}

// MessageReceived tells the Owner about a new Message.
func (n *Notifier) MessageReceived(ctx context.Context, m *store.Message) {
	body := m.Body
	if r := []rune(body); len(r) > 120 { // whole characters, not bytes
		body = string(r[:120]) + "…"
	}
	n.Push(ctx, Payload{Title: "Message from " + m.Name, Body: body, URL: "/owner/inbox"})
}

// Remind emails the Owner about requests waiting longer than 48 hours.
func (n *Notifier) Remind(ctx context.Context) {
	reqs, err := n.store.DueReminders(ctx)
	if err != nil {
		n.log.Error("reminders", "err", err)
		return
	}
	if len(reqs) == 0 || n.cfg.OwnerEmail == "" || !n.mail.Enabled() {
		return
	}
	var b strings.Builder
	if len(reqs) == 1 {
		b.WriteString("1 Access Request has been waiting for more than two days:\n\n")
	} else {
		fmt.Fprintf(&b, "%d Access Requests have been waiting for more than two days:\n\n", len(reqs))
	}
	for _, r := range reqs {
		fmt.Fprintf(&b, "- %s%s (%s), %s\n  %s/owner/inbox/requests/%d\n", r.Name, map[bool]string{true: ", " + r.Company, false: ""}[r.Company != ""], r.Reason, r.VerifiedAt.Format("2 Jan"), n.cfg.Origin(), r.ID)
	}
	b.WriteString("\nUnanswered requests are deleted after 90 days.\n")
	if err := n.mail.Send(ctx, mail.Message{To: n.cfg.OwnerEmail, Subject: "Access Requests waiting", Body: b.String()}); err != nil {
		n.log.Error("reminder mail", "err", err) // not marked: the next round tries again
		return
	}
	if err := n.store.MarkReminded(ctx, reqs); err != nil {
		n.log.Error("reminders", "err", err)
	}
}
