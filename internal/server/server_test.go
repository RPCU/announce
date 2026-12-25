package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RPCU/announce/internal/auth"
	"github.com/RPCU/announce/internal/config"
	"github.com/RPCU/announce/internal/discord"
	"github.com/RPCU/announce/internal/message"
)

func start(t *testing.T, demo bool) (*Server, *httptest.Server) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	cfg := config.Config{Demo: demo, Location: time.UTC, ClientSecret: "s", AdminGroup: "admins"}
	var a *auth.Auth
	if !demo {
		var err error
		if a, err = auth.New(cfg, log); err != nil {
			t.Fatal(err)
		}
	}
	store := message.Demo(time.Now())
	s, err := New(cfg, log, store, discord.New(store, log), a)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, srv
}

func call(t *testing.T, srv *httptest.Server, method, path, body string, header ...string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), method, srv.URL+path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

var routes = [][2]string{
	{"GET", "/api/state"},
	{"POST", "/api/messages"},
	{"PUT", "/api/messages/x"},
	{"POST", "/api/messages/x/end"},
	{"DELETE", "/api/messages/x"},
	{"POST", "/api/presets"},
	{"DELETE", "/api/presets/x"},
	{"PUT", "/api/discord"},
	{"DELETE", "/api/discord"},
}

func TestAdminsOnly(t *testing.T) {
	_, srv := start(t, false)
	for _, r := range routes {
		if code, _ := call(t, srv, r[0], r[1], "{}"); code != 401 {
			t.Errorf("%v: %d", r, code)
		}
	}
	if code, _ := call(t, srv, "GET", "/", ""); code != 302 {
		t.Errorf("page: %d", code)
	}
	if _, err := New(config.Config{}, slog.New(slog.DiscardHandler), nil, nil, nil); err == nil {
		t.Error("starts without sign-in")
	}
}

func TestFeedOnlyHasWhatShows(t *testing.T) {
	_, srv := start(t, false)
	code, body := call(t, srv, "GET", "/feed", "")
	if code != 200 || !strings.Contains(body, "Planned maintenance") || strings.Contains(body, "Happy new year") || strings.Contains(body, `"by"`) {
		t.Errorf("%d %s", code, body)
	}
}

func TestEditing(t *testing.T) {
	s, srv := start(t, true)
	if code, _ := call(t, srv, "POST", "/api/messages", `{"kind":"info","title":"x"}`, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Errorf("another site can write: %d", code)
	}
	if code, body := call(
		t,
		srv,
		"POST",
		"/api/messages",
		`{"kind":"outage","title":"Down","body":"","link":"","start":"","end":"2099-01-01T10:00","ahead":false}`,
	); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if _, body := call(
		t,
		srv,
		"GET",
		"/feed",
		"",
	); !strings.HasPrefix(body, `{"messages":[{"kind":"outage","title":"Down"`) ||
		!strings.Contains(body, "1 January, 10:00") {
		t.Error(body)
	}
	if code, _ := call(t, srv, "POST", "/api/messages", `{"kind":"info","title":"x","end":"tomorrow"}`); code != 400 {
		t.Errorf("bad date: %d", code)
	}
	list := s.store.Read().Messages
	if code, _ := call(t, srv, "POST", "/api/messages/"+list[len(list)-1].ID+"/end", ""); code != 200 {
		t.Errorf("end: %d", code)
	}
	if _, body := call(t, srv, "GET", "/feed", ""); strings.Contains(body, "Down") {
		t.Error("still shows")
	}
}

func TestWebhookStaysSecret(t *testing.T) {
	s, srv := start(t, true)
	token := strings.Repeat("s3cret", 11)
	if code, _ := call(t, srv, "PUT", "/api/discord", `{"webhook":"https://evil.test/api/webhooks/123456789012345678/`+token+`"}`); code != 400 {
		t.Errorf("another site: %d", code)
	}
	code, body := call(t, srv, "PUT", "/api/discord", `{"webhook":"https://discord.com/api/webhooks/123456789012345678/`+token+`"}`)
	if code != 200 || strings.Contains(body, "s3cret") || !strings.Contains(body, `"on":true`) || !strings.Contains(s.store.Read().Webhook, token) {
		t.Errorf("%d %s", code, body)
	}
}

func TestManagedWebhook(t *testing.T) {
	s, srv := start(t, true)
	s.cfg.Webhook = "x"
	for _, method := range []string{"PUT", "DELETE"} {
		if code, _ := call(t, srv, method, "/api/discord", "{}"); code != 409 {
			t.Errorf("%s: %d", method, code)
		}
	}
	if _, body := call(t, srv, "GET", "/api/state", ""); !strings.Contains(body, `"managed":true`) {
		t.Error(body)
	}
}
