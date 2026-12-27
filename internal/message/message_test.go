package message

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func at(hours int) time.Time { return now.Add(time.Duration(hours) * time.Hour) }

func TestWhatShows(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name        string
		m           Message
		state, when string
	}{
		{"open", Message{}, "showing", ""},
		{"until today", Message{End: at(4)}, "showing", "Until 17:00 (Paris time)"},
		{"until tomorrow", Message{Start: at(-1), End: at(24)}, "showing", "Until Sat 26 December, 13:00 (Paris time)"},
		{"over", Message{End: now}, "past", ""},
		{"later", Message{Start: at(24), End: at(26)}, "planned", "From Sat 26 December, 13:00 to 15:00 (Paris time)"},
		{"announced", Message{Start: at(24), Ahead: true}, "showing", "From Sat 26 December, 13:00 (Paris time)"},
	} {
		if got := c.m.State(now); got != c.state {
			t.Errorf("%s: %s", c.name, got)
		}
		if got := c.m.When(now, paris); c.state != "past" && got != c.when {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	d := Data{}
	for i, k := range []string{"info", "outage", "maintenance", "info"} {
		if err := d.Save(Message{Text: Text{Kind: k, Title: k + string(rune('0'+i))}}, "", at(i)); err != nil {
			t.Fatal(err)
		}
	}
	var order string
	for _, m := range d.Showing(at(5)) {
		order += m.Title + " "
	}
	if order != "outage1 maintenance2 info3 info0 " {
		t.Error(order)
	}
}

func TestSave(t *testing.T) {
	ok := Text{Kind: "info", Title: "Hello"}
	for name, m := range map[string]Message{
		"kind": {Text: Text{Kind: "x", Title: "a"}}, "no title": {Text: Text{Kind: "info", Title: " "}},
		"script link": {Text: Text{Kind: "info", Title: "a", Link: "javascript:alert(1)"}},
		"http link":   {Text: Text{Kind: "info", Title: "a", Link: "http://a.test"}},
		"backwards":   {Text: ok, Start: at(3), End: at(2)}, "already over": {Text: ok, End: at(-1)}, "unknown": {ID: "x", Text: ok},
	} {
		if err := (&Data{}).Save(m, "", now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	d := Data{}
	if err := d.Save(Message{Text: ok, Start: at(5), Ahead: true}, "A", now); err != nil {
		t.Fatal(err)
	}
	if err := d.End(d.Messages[0].ID, now); err != nil || d.Messages[0].State(now) != "past" {
		t.Errorf("still there: %v", err)
	}
	for range maxMessages {
		if err := d.Save(Message{Text: ok}, "", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Save(Message{Text: ok}, "", now); err == nil || len(d.Messages) < maxMessages {
		t.Error("a message that shows was dropped")
	}
}

func TestPresets(t *testing.T) {
	for _, p := range Defaults() {
		if err := (&Data{}).AddPreset(p); err != nil {
			t.Errorf("%s: %v", p.Name, err)
		}
	}
	path := filepath.Join(t.TempDir(), "a.json")
	s, err := Open(path)
	if err != nil || len(s.Read().Presets) == 0 {
		t.Fatalf("no presets: %v", err)
	}
	err = s.Update(func(d *Data) error {
		for len(d.Presets) > 0 {
			if err := d.DeletePreset(d.Presets[0].ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil || len(s.Read().Presets) != 0 {
		t.Error("deleted presets came back")
	}
	err = s.Update(func(d *Data) error {
		p := Preset{Name: "Mine", Text: Text{Kind: "info", Title: "a"}}
		if err := d.AddPreset(p); err != nil {
			return err
		}
		p.Name, p.Title = "mine", "b"
		return d.AddPreset(p)
	})
	if p := s.Read().Presets; err != nil || len(p) != 1 || p[0].Title != "b" {
		t.Errorf("%v %+v", err, p)
	}
}

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	if err := Lock(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := Lock(ctx, path); err == nil {
		t.Error("two processes can use the file")
	}
}
