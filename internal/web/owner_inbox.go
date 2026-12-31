package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	mailer "github.com/bpfel/passcard/internal/mail"
	"github.com/bpfel/passcard/internal/notify"
	"github.com/bpfel/passcard/internal/store"
)

func (s *Server) inboxRoutes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /owner/inbox", authed(s.ownerInbox))
	mux.Handle("GET /owner/inbox/requests/{id}", authed(s.ownerRequest))
	mux.Handle("POST /owner/inbox/requests/{id}/approve", authed(s.ownerApprove))
	mux.Handle("POST /owner/inbox/requests/{id}/decline", authed(s.ownerDecline))
	mux.Handle("POST /owner/inbox/messages/{id}/delete", authed(s.ownerMessageDelete))
	mux.Handle("GET /owner/stats", authed(s.ownerStats))
	mux.Handle("GET /owner/api/push/key", authed(s.pushKey))
	mux.Handle("POST /owner/api/push/subscribe", authed(s.pushSubscribe))
	mux.Handle("POST /owner/api/push/test", authed(s.pushTest))
}

type requestRow struct {
	*store.Request
	ReasonLabel, When string
}

type inboxPage struct {
	Requests []requestRow
	Messages []messageRow
}

type messageRow struct {
	*store.Message
	When   string
	Unread bool
}

func (s *Server) ownerInbox(w http.ResponseWriter, r *http.Request) {
	reqs, err := s.store.Requests(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	msgs, err := s.store.Messages(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	var page inboxPage
	for _, q := range reqs {
		page.Requests = append(page.Requests, requestRow{q, ui["en"]["reason_"+q.Reason], ago(s.store.Now(), q.CreatedAt)})
	}
	var newest int64
	for _, m := range msgs {
		page.Messages = append(page.Messages, messageRow{m, ago(s.store.Now(), m.CreatedAt), m.ReadAt.IsZero()})
		newest = max(newest, m.ID)
	}
	s.renderOwner(w, r, http.StatusOK, "owner_inbox", "Inbox", page)
	_ = s.store.MarkMessagesRead(r.Context(), newest) // shown once, now read
}

func (s *Server) requestFromPath(w http.ResponseWriter, r *http.Request) *store.Request {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	q, err := s.store.Request(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && q.Status == store.StatusUnverified) {
		http.NotFound(w, r)
		return nil
	}
	if err != nil {
		s.fail(w, err)
		return nil
	}
	return q
}

func (s *Server) ownerRequest(w http.ResponseWriter, r *http.Request) {
	q := s.requestFromPath(w, r)
	if q == nil {
		return
	}
	s.renderOwner(w, r, http.StatusOK, "owner_request", q.Name, requestRow{q, ui["en"]["reason_"+q.Reason], q.CreatedAt.Format("2 Jan 2006 15:04")})
}

func (s *Server) ownerApprove(w http.ResponseWriter, r *http.Request) {
	q := s.requestFromPath(w, r)
	if q == nil {
		return
	}
	approved, p, err := s.store.ApproveRequest(r.Context(), q.ID)
	if err != nil {
		s.renderOwner(w, r, http.StatusConflict, "owner_request", q.Name, requestRow{q, ui["en"]["reason_"+q.Reason], q.CreatedAt.Format("2 Jan 2006 15:04")}, err.Error())
		return
	}
	q = approved
	s.count(r, "request:approved")
	lang := s.langOr(q.Lang)
	body := fmt.Sprintf(ui[lang]["mail_pass_body"], q.Name, s.profile.Owner.Name, s.passURL(p), s.profile.Owner.Name)
	err = s.mail.Send(r.Context(), mailer.Message{To: q.Email, Subject: fmt.Sprintf(ui[lang]["mail_pass_subject"], s.profile.Owner.Name), Body: body, ReplyTo: s.profile.Contact.PrivacyEmail})
	target := "/owner/passes/" + strconv.FormatInt(p.ID, 10)
	if err != nil {
		s.log.Error("pass mail", "err", err)
		target += "?mail=failed"
	} else {
		target += "?mail=sent"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) ownerDecline(w http.ResponseWriter, r *http.Request) {
	q := s.requestFromPath(w, r)
	if q == nil {
		return
	}
	if err := s.store.DeclineRequest(r.Context(), q.ID); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/owner/inbox", http.StatusSeeOther)
}

func (s *Server) ownerMessageDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.store.DeleteMessage(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/owner/inbox", http.StatusSeeOther)
}

func (s *Server) pushKey(w http.ResponseWriter, r *http.Request) {
	if s.push == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "push is not available"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": s.push.PublicKey()})
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var sub struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&sub); err != nil || sub.Endpoint == "" || sub.Keys.Auth == "" || sub.Keys.P256dh == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad subscription"})
		return
	}
	if len(sub.Endpoint) > 1000 || !(len(sub.Endpoint) > 8 && sub.Endpoint[:8] == "https://") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad endpoint"})
		return
	}
	if err := s.store.AddPushSubscription(r.Context(), store.PushSubscription{Endpoint: sub.Endpoint, P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth}, s.cookie(r, ownerCookie), r.UserAgent()); err != nil {
		s.failJSON(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) {
	if s.push != nil {
		s.push.Push(r.Context(), notify.Payload{Title: "Test", Body: "Notifications work.", URL: "/owner/"})
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
