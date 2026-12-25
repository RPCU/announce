// Package message holds the announcements, and decides which ones show.
package message

import (
	"crypto/rand"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxMessages = 200
	maxPresets  = 50
)

// Kinds, from the calmest to the worst.
var Kinds = []string{"info", "maintenance", "outage"}

// ErrNotFound means the message or preset is gone.
var ErrNotFound = errors.New("That no longer exists. Reload the page.")

// Data is everything the app stores.
type Data struct {
	Messages []Message `json:"messages"`
	Presets  []Preset  `json:"presets"`
	// Webhook is the Discord channel's address. A secret: never shown again.
	Webhook string `json:"webhook,omitempty"`
	// Gone are the Discord posts to delete.
	Gone []string `json:"gone,omitempty"`
}

// Text is what people read.
type Text struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Link  string `json:"link"`
}

// Message is an announcement.
type Message struct {
	ID string `json:"id"`
	Text
	// Start and End are when it applies; zero means now, and until removed.
	Start time.Time `json:"start,omitzero"`
	End   time.Time `json:"end,omitzero"`
	// Ahead shows it before Start too.
	Ahead   bool      `json:"ahead"`
	Created time.Time `json:"created"`
	By      string    `json:"by"`
	// Discord repeats it there, as Post, last sent as Posted (a hash).
	Discord bool   `json:"discord"`
	Post    string `json:"post,omitempty"`
	Posted  string `json:"posted,omitempty"`
}

// Preset is a text to start from.
type Preset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Text
	// Hours is how long it usually lasts; 0 leaves the end open.
	Hours int `json:"hours"`
}

// Defaults are the presets of a new installation.
func Defaults() []Preset {
	list := []Preset{
		{Name: "Planned maintenance", Hours: 2, Text: Text{
			Kind: "maintenance", Title: "Planned maintenance", Body: "Some services may be unavailable for a while. Nothing to do on your side.",
		}},
		{Name: "Media maintenance", Hours: 4, Text: Text{
			Kind: "maintenance", Title: "Jellyfin and the media apps are down for maintenance", Body: "They will be back once the work is done.",
		}},
		{Name: "Disk replacement", Hours: 6, Text: Text{
			Kind: "maintenance", Title: "We are replacing a disk", Body: "Services may be slow or unavailable for short moments.",
		}},
		{Name: "Updates", Hours: 1, Text: Text{Kind: "maintenance", Title: "Updates in progress", Body: "Expect short interruptions while services restart."}},
		{Name: "Slow services", Text: Text{Kind: "info", Title: "Services may be slow", Body: "We know about it and are working on it."}},
		{
			Name: "Outage",
			Text: Text{Kind: "outage", Title: "Some services are down", Body: "We know about it and are working on it. Thanks for your patience."},
		},
		{Name: "Back to normal", Hours: 24, Text: Text{Kind: "info", Title: "Everything is back to normal", Body: "Thanks for your patience."}},
	}
	for i := range list {
		list[i].ID = newID()
	}
	return list
}

func newID() string { return strings.ToLower(rand.Text()) }

func clean(s string, limit int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit
}

func (t *Text) check() error {
	var ok bool
	if !slices.Contains(Kinds, t.Kind) {
		return errors.New("Choose what kind of message it is.")
	}
	if t.Title, ok = clean(t.Title, 120); !ok || t.Title == "" {
		return errors.New("Give the message a title of 120 characters at most.")
	}
	if t.Body, ok = clean(t.Body, 600); !ok {
		return errors.New("The text is limited to 600 characters.")
	}
	if t.Link, ok = clean(t.Link, 300); !ok {
		return errors.New("The link is too long.")
	}
	if t.Link != "" {
		if u, err := url.Parse(t.Link); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return errors.New("The link has to be a full https:// address.")
		}
	}
	return nil
}

// Save adds a message, or changes the one with m.ID.
func (d *Data) Save(m Message, by string, now time.Time) error {
	if err := m.check(); err != nil {
		return err
	}
	if !m.End.IsZero() {
		if !m.Start.IsZero() && !m.End.After(m.Start) {
			return errors.New("The end has to be after the start.")
		}
		if !m.End.After(now) {
			return errors.New("The end is in the past, so nobody would see it.")
		}
	}
	if m.ID == "" {
		m.ID, m.Created, m.By = newID(), now.UTC().Truncate(time.Second), by
		d.Messages = append(d.Messages, m)
		// The oldest ones that are over make room.
		for len(d.Messages) > maxMessages {
			i := slices.IndexFunc(d.Messages, func(o Message) bool { return o.State(now) == "past" })
			if i < 0 {
				return errors.New("There are too many messages. Delete some first.")
			}
			d.Messages = slices.Delete(d.Messages, i, i+1)
		}
		return nil
	}
	old := d.message(m.ID)
	if old == nil {
		return ErrNotFound
	}
	m.Created, m.By, m.Post, m.Posted = old.Created, by, old.Post, old.Posted
	if !m.Discord && m.Post != "" {
		d.Gone = append(d.Gone, m.Post)
		m.Post, m.Posted = "", ""
	}
	*old = m
	return nil
}

func (d *Data) message(id string) *Message {
	i := slices.IndexFunc(d.Messages, func(m Message) bool { return m.ID == id })
	if i < 0 {
		return nil
	}
	return &d.Messages[i]
}

// End takes a message off the homepage and keeps it in the list.
func (d *Data) End(id string, now time.Time) error {
	m := d.message(id)
	if m == nil {
		return ErrNotFound
	}
	now = now.UTC().Truncate(time.Second)
	if m.Start.After(now) {
		m.Start = now
	}
	m.End = now
	return nil
}

// Delete removes a message.
func (d *Data) Delete(id string) error {
	m := d.message(id)
	if m == nil {
		return ErrNotFound
	}
	if m.Post != "" {
		d.Gone = append(d.Gone, m.Post)
	}
	d.Messages = slices.DeleteFunc(d.Messages, func(m Message) bool { return m.ID == id })
	return nil
}

// SetPost remembers a message's Discord post. If the message was deleted or
// taken off Discord meanwhile, the post goes too.
func (d *Data) SetPost(id, post, posted string) {
	if m := d.message(id); m != nil && m.Discord {
		m.Post, m.Posted = post, posted
	} else if !slices.Contains(d.Gone, post) {
		d.Gone = append(d.Gone, post)
	}
}

// Forget drops a post that was deleted.
func (d *Data) Forget(post string) {
	d.Gone = slices.DeleteFunc(d.Gone, func(p string) bool { return p == post })
}

// SetWebhook changes the channel. The posts in the old one stay as they are.
func (d *Data) SetWebhook(webhook string) {
	if d.Webhook == webhook {
		return
	}
	d.Webhook, d.Gone = webhook, nil
	for i := range d.Messages {
		if d.Messages[i].Post != "" {
			d.Messages[i].Discord, d.Messages[i].Post, d.Messages[i].Posted = false, "", ""
		}
	}
}

// AddPreset adds a preset, replacing the one with the same name.
func (d *Data) AddPreset(p Preset) error {
	var ok bool
	if p.Name, ok = clean(p.Name, 40); !ok || p.Name == "" {
		return errors.New("Give the preset a name of 40 characters at most.")
	}
	if err := p.check(); err != nil {
		return err
	}
	if p.Hours < 0 || p.Hours > 24*60 {
		return errors.New("A preset lasts 60 days at most.")
	}
	p.ID = newID()
	if i := slices.IndexFunc(d.Presets, func(o Preset) bool { return strings.EqualFold(o.Name, p.Name) }); i >= 0 {
		d.Presets[i] = p
		return nil
	}
	if len(d.Presets) >= maxPresets {
		return errors.New("There are too many presets. Delete some first.")
	}
	d.Presets = append(d.Presets, p)
	return nil
}

// DeletePreset removes a preset.
func (d *Data) DeletePreset(id string) error {
	n := len(d.Presets)
	d.Presets = slices.DeleteFunc(d.Presets, func(p Preset) bool { return p.ID == id })
	if len(d.Presets) == n {
		return ErrNotFound
	}
	return nil
}

// State is "showing", "planned" (not on the homepage yet) or "past".
func (m Message) State(now time.Time) string {
	switch {
	case !m.End.IsZero() && !now.Before(m.End):
		return "past"
	case now.Before(m.Start) && !m.Ahead:
		return "planned"
	default:
		return "showing"
	}
}

// When says when it applies, in words.
func (m Message) When(now time.Time, loc *time.Location) string {
	const full, clock = "Mon 2 January, 15:04", "15:04"
	end := func(from time.Time) string {
		e := m.End.In(loc)
		if from.In(loc).Format(time.DateOnly) == e.Format(time.DateOnly) {
			return e.Format(clock)
		}
		return e.Format(full)
	}
	zone := " (" + loc.String()[strings.LastIndex(loc.String(), "/")+1:] + " time)"
	switch {
	case now.Before(m.Start) && m.End.IsZero():
		return "From " + m.Start.In(loc).Format(full) + zone
	case now.Before(m.Start):
		return "From " + m.Start.In(loc).Format(full) + " to " + end(m.Start) + zone
	case !m.End.IsZero():
		return "Until " + end(now) + zone
	default:
		return ""
	}
}

// Showing lists what the homepage shows: the worst first, then the newest.
func (d *Data) Showing(now time.Time) []Message {
	out := []Message{}
	for _, m := range d.Messages {
		if m.State(now) == "showing" {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(x, y Message) int {
		if c := slices.Index(Kinds, y.Kind) - slices.Index(Kinds, x.Kind); c != 0 {
			return c
		}
		return y.Created.Compare(x.Created)
	})
	return out
}
