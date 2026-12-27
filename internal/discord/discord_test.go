package discord

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RPCU/announce/internal/message"
)

var now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func TestHook(t *testing.T) {
	token := strings.Repeat("aB3_-", 13)
	for address, ok := range map[string]bool{
		"https://discord.com/api/webhooks/123456789012345678/" + token:              true,
		" https://canary.discord.com/api/v10/webhooks/123456789012345678/" + token:  true,
		"http://discord.com/api/webhooks/123456789012345678/" + token:               false,
		"https://discord.com.evil.test/api/webhooks/123456789012345678/" + token:    false,
		"https://discord.com/api/webhooks/123456789012345678/" + token + "/../../x": false,
		"https://discord.com/api/webhooks/123456789012345678/" + token + "?x=":      false,
		"": false,
	} {
		if _, err := Hook(address); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
}

// TestLife follows one message: planned, posted once, edited, ended, deleted.
func TestLife(t *testing.T) {
	var calls []string
	var last string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls, last = append(calls, r.Method+" "+r.URL.String()), string(b)
		w.WriteHeader(status)
		io.WriteString(w, `{"id":"77"}`)
	}))
	defer srv.Close()
	store := message.Memory(message.Data{Webhook: srv.URL + "/hook"})
	p := New(store, slog.New(slog.DiscardHandler))
	do := func(f func(*message.Data) error) {
		t.Helper()
		if err := store.Update(f); err != nil {
			t.Fatal(err)
		}
	}
	step := func(at time.Time, want string) {
		t.Helper()
		calls = nil
		err := p.sync(context.Background(), at)
		if got := strings.Join(calls, ","); got != want || (err != nil) != (status != 200) {
			t.Errorf("got %q, want %q (%v)", got, want, err)
		}
		if err != nil && strings.Contains(err.Error(), srv.URL) {
			t.Errorf("the address leaks: %v", err)
		}
	}
	m := message.Message{Text: message.Text{Kind: "maintenance", Title: "Disk *swap* @everyone", Body: "a\nb"}, Start: now.Add(time.Hour), Discord: true}
	do(func(d *message.Data) error { return d.Save(m, "", now) })
	do(func(d *message.Data) error { return d.Save(message.Message{Text: m.Text}, "", now) }) // homepage only
	m.ID = store.Read().Messages[0].ID
	step(now, "")
	later := now.Add(2 * time.Hour)
	status = 500
	step(later, "POST /hook?wait=true")
	status = 200
	step(later, "POST /hook?wait=true")
	if !strings.Contains(last, `"parse":[]`) || !strings.Contains(last, `Disk \\*swap\\*`) || !strings.Contains(last, `a\nb`) ||
		!strings.Contains(last, "\\u003ct:") {
		t.Error(last)
	}
	step(later, "")
	m.Title = "Changed"
	do(func(d *message.Data) error { return d.Save(m, "", later) })
	step(later, "PATCH /hook/messages/77")
	do(func(d *message.Data) error { return d.End(m.ID, later) })
	step(later, "PATCH /hook/messages/77")
	var got payload
	if err := json.Unmarshal([]byte(last), &got); err != nil || got.Embeds[0].Color != gray || !strings.Contains(got.Embeds[0].Title, "~~Changed~~") {
		t.Error(last)
	}
	step(later.Add(time.Hour), "")
	do(func(d *message.Data) error { return d.Delete(m.ID) })
	step(later, "DELETE /hook/messages/77")
	step(later, "")
}

func TestDeletedWhilePosting(t *testing.T) {
	d := message.Data{}
	d.SetPost("x", "9", "h")
	if len(d.Gone) != 1 {
		t.Error("the post stays on Discord")
	}
}

func TestStoppingKeepsThePost(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		stop() // while the post is on its way
		time.Sleep(50 * time.Millisecond)
		io.WriteString(w, `{"id":"77"}`)
	}))
	defer srv.Close()
	d := message.Data{Webhook: srv.URL + "/hook"}
	for range 2 {
		if err := d.Save(message.Message{Text: message.Text{Kind: "info", Title: "a"}, Discord: true}, "", now); err != nil {
			t.Fatal(err)
		}
	}
	store := message.Memory(d)
	New(store, slog.New(slog.DiscardHandler)).sync(ctx, now)
	if m := store.Read().Messages; n != 1 || m[0].Post != "77" || m[1].Post != "" {
		t.Errorf("%d posts, %+v", n, m)
	}
}

func TestEscape(t *testing.T) {
	for text, want := range map[string]string{
		"*a_b*":                         "\\*a\\_b\\*",
		"See https://a.test/b_c_d, a_b": "See https://a.test/b_c_d, a\\_b",
		"[free](https://evil.test/a_b)": "\\[free](https://evil.test/a_b)",
	} {
		if got := escape(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}
