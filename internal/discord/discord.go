// Package discord repeats the announcements in a Discord channel, through a
// webhook: posted when they show, edited when they change or end.
package discord

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/RPCU/announce/internal/message"
)

// Discord can't load images from the page, which is internal.
const icon = "https://raw.githubusercontent.com/RPCU/announce/main/web/static/app-icon.png"

// Only Discord's own addresses: the app calls what is typed here.
var hook = regexp.MustCompile(`^https://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/(?:v\d+/)?webhooks/(\d{15,22}/[A-Za-z0-9_-]{50,100})/?$`)

// Hook checks a webhook's address and returns it in its shortest form.
func Hook(address string) (string, error) {
	m := hook.FindStringSubmatch(strings.TrimSpace(address))
	if m == nil {
		return "", errors.New("That is not a Discord webhook address.")
	}
	return "https://discord.com/api/webhooks/" + m[1], nil
}

type embed struct {
	Author      author  `json:"author"`
	Title       string  `json:"title"`
	URL         string  `json:"url,omitempty"`
	Description string  `json:"description,omitempty"`
	Color       int     `json:"color"`
	Fields      []field `json:"fields,omitempty"`
}

type author struct {
	Name string `json:"name"`
	Icon string `json:"icon_url"`
}

type field struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

type payload struct {
	Username string   `json:"username,omitempty"`
	Avatar   string   `json:"avatar_url,omitempty"`
	Embeds   []embed  `json:"embeds"`
	Mentions mentions `json:"allowed_mentions"`
}

// mentions tags nobody, whatever a message contains.
type mentions struct {
	Parse []string `json:"parse"`
}

// The homepage banner's colours.
var kinds = map[string]struct {
	emoji, name string
	color       int
}{
	"info":        {"📣", "Information", 0x42B0E5},
	"maintenance": {"🛠️", "Maintenance", 0xF3B34C},
	"outage":      {"🚨", "Outage", 0xE65769},
}

const gray = 0x5C6780

var escaper = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, "<", `\<`, "[", `\[`, "#", `\#`, "> ", `\> `, "- ", `\- `)

// A backslash in a link would become part of its address.
var link = regexp.MustCompile(`https?://[\w.~:/?#@!$&'()*+,;=%-]+`)

// escape is for texts, which may have links.
func escape(s string) string {
	var out strings.Builder
	last := 0
	for _, at := range link.FindAllStringIndex(s, -1) {
		out.WriteString(escaper.Replace(s[last:at[0]]) + s[at[0]:at[1]])
		last = at[1]
	}
	return out.String() + escaper.Replace(s[last:])
}

// stamp is a moment Discord shows in each reader's own time zone.
func stamp(t time.Time) string { return fmt.Sprintf("<t:%d:f>\n<t:%d:R>", t.Unix(), t.Unix()) }

func build(m message.Message, now time.Time) payload {
	k := kinds[m.Kind]
	e := embed{
		Author: author{"RPCU · " + k.name, icon}, Title: k.emoji + " " + escaper.Replace(m.Title), URL: m.Link,
		Description: escape(m.Body), Color: k.color,
	}
	if !m.Start.IsZero() {
		e.Fields = append(e.Fields, field{"From", stamp(m.Start), true})
	}
	if !m.End.IsZero() {
		e.Fields = append(e.Fields, field{"Until", stamp(m.End), true})
	}
	if m.State(now) == "past" {
		e.Author.Name += " · over"
		e.Title, e.Color = "✅ ~~"+escaper.Replace(m.Title)+"~~", gray
	}
	return payload{Embeds: []embed{e}, Mentions: mentions{[]string{}}}
}

func hash(p payload) string {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// errGone means Discord no longer has the message or the webhook.
var errGone = errors.New("Discord no longer has that webhook. Set it up again.")

// Poster keeps Discord up to date.
type Poster struct {
	store  *message.Store
	log    *slog.Logger
	client *http.Client
	wake   chan struct{}

	mu       sync.Mutex
	problem  string            // why the last post failed, for the page
	unstored map[string]string // posted, but the save failed: must not be posted twice
}

// New prepares the poster.
func New(store *message.Store, log *slog.Logger) *Poster {
	return &Poster{
		store: store, log: log, wake: make(chan struct{}, 1), unstored: map[string]string{},
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Wake makes Run look now.
func (p *Poster) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Problem is why Discord is behind; empty when it is not.
func (p *Poster) Problem() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.problem
}

// Run follows the messages until ctx ends.
func (p *Poster) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		err := p.sync(ctx, time.Now())
		if ctx.Err() != nil {
			return
		}
		text := ""
		if err != nil {
			text = err.Error()
			p.log.Warn("post to Discord", "error", err)
		}
		p.mu.Lock()
		p.problem = text
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.wake:
		}
	}
}

// sync brings Discord in line with the messages. What fails is tried again at
// the next round.
func (p *Poster) sync(ctx context.Context, now time.Time) error {
	d := p.store.Read()
	if d.Webhook == "" {
		return nil
	}
	// What was started is finished even if the app stops: a post that is out
	// already has to be remembered. The client has its own time limit.
	stopped := ctx.Err
	ctx = context.WithoutCancel(ctx)
	var errs []error
	for _, post := range d.Gone {
		if stopped() != nil {
			return errors.Join(errs...)
		}
		err := p.call(ctx, http.MethodDelete, d.Webhook+"/messages/"+post, nil, nil)
		if err == nil || errors.Is(err, errGone) {
			err = p.store.Update(func(d *message.Data) error { d.Forget(post); return nil })
		}
		errs = append(errs, err)
	}
	for _, m := range d.Messages {
		if stopped() != nil {
			return errors.Join(errs...)
		}
		if !m.Discord || (m.Post == "" && m.State(now) != "showing") {
			continue
		}
		want := build(m, now)
		sum := hash(want)
		post := m.Post
		switch {
		case post == "" && p.unstored[m.ID] != "":
			// The text may have changed since: without a hash it is edited next.
			post, sum = p.unstored[m.ID], ""
		case post == "":
			var made struct {
				ID string `json:"id"`
			}
			want.Username, want.Avatar = "RPCU Announcements", icon
			if err := p.call(ctx, http.MethodPost, d.Webhook+"?wait=true", want, &made); err != nil {
				errs = append(errs, err)
				continue
			}
			post = made.ID
			p.unstored[m.ID] = post
		case m.Posted == sum:
			continue
		default:
			// Someone may have deleted it on Discord: that's fine.
			if err := p.call(ctx, http.MethodPatch, d.Webhook+"/messages/"+post, want, nil); err != nil && !errors.Is(err, errGone) {
				errs = append(errs, err)
				continue
			}
		}
		err := p.store.Update(func(d *message.Data) error { d.SetPost(m.ID, post, sum); return nil })
		if err == nil {
			delete(p.unstored, m.ID)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Test posts a sample.
func (p *Poster) Test(ctx context.Context, webhook string) error {
	w := build(message.Message{Text: message.Text{Kind: "info", Title: "Announcements will arrive here", Body: "This is only a test."}}, time.Now())
	w.Username, w.Avatar = "RPCU Announcements", icon
	return p.call(ctx, http.MethodPost, webhook+"?wait=true", w, nil)
}

// call never puts the address in an error: it is a secret.
func (p *Poster) call(ctx context.Context, method, address string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("could not prepare the call to Discord")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("Discord did not answer: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusUnauthorized:
		return errGone
	case res.StatusCode >= 300:
		return errors.New("Discord answered " + res.Status + ".")
	case err != nil || out == nil:
		return err
	}
	return json.Unmarshal(b, out)
}
