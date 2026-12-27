// Package server is the HTTP side: the page, the sign-in and the JSON API.
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/RPCU/announce/internal/auth"
	"github.com/RPCU/announce/internal/config"
	"github.com/RPCU/announce/internal/discord"
	"github.com/RPCU/announce/internal/message"
	"github.com/RPCU/announce/web"
)

// Server serves the app.
type Server struct {
	cfg    config.Config
	log    *slog.Logger
	store  *message.Store
	chat   *discord.Poster
	auth   *auth.Auth // nil in demo mode
	assets map[string]asset
	notice *template.Template
}

type asset struct {
	body []byte
	etag string
}

type userKey struct{}

// New prepares the server. a may be nil only in demo mode.
func New(cfg config.Config, log *slog.Logger, store *message.Store, chat *discord.Poster, a *auth.Auth) (*Server, error) {
	if a == nil && !cfg.Demo {
		return nil, errors.New("sign-in is required outside demo mode")
	}
	s := &Server{cfg: cfg, log: log, store: store, chat: chat, auth: a, assets: map[string]asset{}}
	err := fs.WalkDir(web.FS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := web.FS.ReadFile(p)
		sum := sha256.Sum256(b)
		s.assets[strings.TrimPrefix(p, "static/")] = asset{b, `"` + hex.EncodeToString(sum[:8]) + `"`}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.notice, err = template.ParseFS(web.FS, "notice.html")
	return s, err
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /static/{file}", func(w http.ResponseWriter, r *http.Request) { s.asset(w, r, r.PathValue("file")) })
	mux.HandleFunc("GET /auth/login", s.login)
	mux.HandleFunc("GET /auth/callback", s.callback)
	mux.HandleFunc("GET /auth/signed-out", s.signedOut)
	mux.HandleFunc("POST /auth/logout", s.logout)

	mux.HandleFunc("GET /{$}", s.private(func(w http.ResponseWriter, r *http.Request) { s.asset(w, r, "index.html") }))
	mux.HandleFunc("GET /api/state", s.private(s.state))
	mux.HandleFunc("POST /api/messages", s.private(s.save))
	mux.HandleFunc("PUT /api/messages/{id}", s.private(s.save))
	mux.HandleFunc("POST /api/messages/{id}/end", s.private(s.end))
	mux.HandleFunc("DELETE /api/messages/{id}", s.private(s.delete))
	mux.HandleFunc("POST /api/presets", s.private(s.addPreset))
	mux.HandleFunc("DELETE /api/presets/{id}", s.private(s.deletePreset))

	mux.HandleFunc("PUT /api/discord", s.private(s.unmanaged(s.setDiscord)))
	mux.HandleFunc("DELETE /api/discord", s.private(s.unmanaged(s.noDiscord)))

	// What the homepage shows, so public already.
	mux.HandleFunc("GET /feed", s.feed)

	// Refuses writes coming from another site, on top of the SameSite cookie.
	return headers(http.NewCrossOriginProtection().Handler(mux))
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; "+
			"img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request, name string) {
	a, ok := s.assets[name]
	if !ok || (name == "index.html" && r.URL.Path != "/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", a.etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.body))
}

// private lets only signed-in admins through.
func (s *Server) private(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, auth.User{Subject: "demo", Name: "Demo", Admin: true})))
			return
		}
		u, ok := s.auth.User(r)
		switch {
		case ok && u.Admin:
			next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
		case ok && r.URL.Path == "/":
			s.auth.Logout(w, r)
			s.showNotice(
				w,
				http.StatusForbidden,
				notice{"Admins only", "Your account works, but only RPCU admins can write announcements.", "Use another account"},
			)
		case ok:
			fail(w, http.StatusForbidden, "Only admins can do this.")
		case r.URL.Path == "/":
			http.Redirect(w, r, "/auth/login", http.StatusFound)
		default:
			fail(w, http.StatusUnauthorized, "Your session ended. Sign in again.")
		}
	}
}

type notice struct {
	Title, Text, Button string
}

func (s *Server) showNotice(w http.ResponseWriter, code int, n notice) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if err := s.notice.Execute(w, n); err != nil {
		s.log.Warn("render page", "error", err)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if err := s.auth.Login(w, r); err != nil {
		s.log.Warn("start sign-in", "error", err)
		s.showNotice(w, http.StatusBadGateway, notice{"Sign-in is unavailable", "The RPCU login server did not answer. Try again in a minute.", "Try again"})
	}
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	u, err := s.auth.Callback(w, r)
	if err != nil {
		s.log.Warn("sign-in failed", "reason", err)
		s.showNotice(w, http.StatusBadRequest, notice{"Sign-in didn't finish", "It took too long or was started in another tab.", "Sign in again"})
		return
	}
	s.log.Info("signed in", "user", u.Subject, "admin", u.Admin)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		s.auth.Logout(w, r)
	}
	http.Redirect(w, r, "/auth/signed-out", http.StatusSeeOther)
}

func (s *Server) signedOut(w http.ResponseWriter, _ *http.Request) {
	s.showNotice(w, http.StatusOK, notice{"You're signed out", "See you next time.", "Sign in"})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

func user(r *http.Request) auth.User {
	u, _ := r.Context().Value(userKey{}).(auth.User)
	return u
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "The page sent something unexpected. Reload it.")
		return false
	}
	return true
}

// change applies f, records who did it and answers with the new state.
func (s *Server) change(w http.ResponseWriter, r *http.Request, action string, f func(*message.Data) error) {
	err := s.store.Update(f)
	var save *message.SaveError
	switch {
	case err == nil:
		s.log.Info("audit", "action", action, "user", user(r).Subject, "path", r.URL.Path)
		s.chat.Wake()
		s.state(w, r)
	case errors.Is(err, message.ErrNotFound):
		fail(w, http.StatusNotFound, err.Error())
	case errors.As(err, &save):
		s.log.Warn(action, "error", err)
		fail(w, http.StatusInternalServerError, "Could not save. The app's logs have the details.")
	default:
		fail(w, http.StatusBadRequest, err.Error())
	}
}

// local is how the page writes a moment, in the app's time zone.
const local = "2006-01-02T15:04"

func (s *Server) local(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(s.cfg.Location).Format(local)
}

type view struct {
	message.Message
	// Start and End replace the message's: local time.
	Start string `json:"start"`
	End   string `json:"end"`
	State string `json:"state"`
	When  string `json:"when"`
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	d, now := s.store.Read(), time.Now()
	list := []view{}
	for _, m := range d.Messages {
		list = append(list, view{m, s.local(m.Start), s.local(m.End), m.State(now), m.When(now, s.cfg.Location)})
	}
	reply(w, http.StatusOK, map[string]any{
		"name": user(r).Name, "demo": s.cfg.Demo, "now": s.local(now), "timezone": s.cfg.Location.String(),
		"messages": list, "presets": d.Presets,
		"discord": map[string]any{"on": d.Webhook != "", "problem": s.chat.Problem(), "managed": s.cfg.Webhook != ""},
	})
}

// feed is what the homepage's widget reads.
func (s *Server) feed(w http.ResponseWriter, _ *http.Request) {
	type item struct {
		message.Text
		When string `json:"when"`
	}
	now, out := time.Now(), []item{}
	for _, m := range s.store.Read().Showing(now) {
		out = append(out, item{m.Text, m.When(now, s.cfg.Location)})
	}
	reply(w, http.StatusOK, map[string]any{"messages": out})
}

func (s *Server) save(w http.ResponseWriter, r *http.Request) {
	var in struct {
		message.Text
		Start string `json:"start"`
		End   string `json:"end"`
		Ahead bool   `json:"ahead"`
		// Discord repeats the message there.
		Discord bool `json:"discord"`
	}
	if !read(w, r, &in) {
		return
	}
	m := message.Message{ID: r.PathValue("id"), Text: in.Text, Ahead: in.Ahead, Discord: in.Discord}
	for _, t := range []struct {
		text string
		to   *time.Time
	}{{in.Start, &m.Start}, {in.End, &m.End}} {
		if t.text == "" {
			continue
		}
		v, err := time.ParseInLocation(local, t.text, s.cfg.Location)
		if err != nil || v.Year() < 2020 || v.Year() > 2100 {
			fail(w, http.StatusBadRequest, "Check the dates.")
			return
		}
		*t.to = v.UTC()
	}
	s.change(w, r, "save message", func(d *message.Data) error { return d.Save(m, user(r).Name, time.Now()) })
}

func (s *Server) end(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "end message", func(d *message.Data) error { return d.End(r.PathValue("id"), time.Now()) })
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "delete message", func(d *message.Data) error { return d.Delete(r.PathValue("id")) })
}

func (s *Server) addPreset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		message.Text
		Hours int `json:"hours"`
	}
	if read(w, r, &in) {
		s.change(w, r, "add preset", func(d *message.Data) error {
			return d.AddPreset(message.Preset{Name: in.Name, Text: in.Text, Hours: in.Hours})
		})
	}
}

func (s *Server) deletePreset(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "delete preset", func(d *message.Data) error { return d.DeletePreset(r.PathValue("id")) })
}

// unmanaged refuses changes to a webhook that comes from the configuration.
func (s *Server) unmanaged(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Webhook != "" {
			fail(w, http.StatusConflict, "The Discord webhook is set in the app's configuration.")
			return
		}
		next(w, r)
	}
}

// setDiscord keeps a webhook that works: it has to take a test post first.
func (s *Server) setDiscord(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Webhook string `json:"webhook"`
	}
	if !read(w, r, &in) {
		return
	}
	address, err := discord.Hook(in.Webhook)
	if err == nil && !s.cfg.Demo {
		err = s.chat.Test(r.Context(), address)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.change(w, r, "connect Discord", func(d *message.Data) error { d.SetWebhook(address); return nil })
}

func (s *Server) noDiscord(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "disconnect Discord", func(d *message.Data) error { d.SetWebhook(""); return nil })
}
