package message

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Store keeps the Data in one JSON file. One process at a time.
type Store struct {
	path string // empty: memory only
	mu   sync.Mutex
	data atomic.Pointer[Data]
}

// Memory returns a store that forgets.
func Memory(d Data) *Store {
	s := &Store{}
	s.data.Store(&d)
	return s
}

// Demo returns a store with made-up messages.
func Demo(now time.Time) *Store {
	d := Data{Presets: Defaults()}
	day := now.Truncate(time.Hour)
	for _, m := range []Message{
		{Text: Text{Kind: "info", Title: "New films were added", Body: "Have a look on Jellyfin.", Link: "https://jellyfin.example"}},
		{Text: Text{Kind: "maintenance", Title: "Planned maintenance", Body: "Some services may be unavailable."}, Start: day.Add(48 * time.Hour), End: day.Add(50 * time.Hour), Ahead: true},
		{Text: Text{Kind: "info", Title: "Happy new year!"}, Start: day.Add(200 * time.Hour)},
	} {
		if err := d.Save(m, "Demo", now); err != nil {
			panic(err)
		}
	}
	return Memory(d)
}

// Lock waits until no other process uses the file, and keeps it until this one
// ends. During an update the old one may still be saving what it posted.
func Lock(ctx context.Context, path string) error {
	fd, err := syscall.Open(path+".lock", syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("open %s.lock: %w", path, err)
	}
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			syscall.Close(fd)
			return fmt.Errorf("lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			syscall.Close(fd)
			return fmt.Errorf("another process uses %s", path)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Open reads the file, or starts empty if there is none.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	d := Data{Messages: []Message{}, Presets: Defaults()}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Fail at startup, not at the first change.
		b, err := json.Marshal(d)
		if err == nil {
			err = s.write(append(b, '\n'))
		}
		if err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		// The file has its own presets, or none if they were all deleted.
		d.Presets = []Preset{}
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
	}
	s.data.Store(&d)
	return s, nil
}

// Read returns the current data. It must not be changed.
func (s *Store) Read() *Data { return s.data.Load() }

// Update changes a copy of the data and keeps it if f and the write succeed.
func (s *Store) Update(f func(*Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := json.Marshal(s.data.Load())
	if err != nil {
		return err
	}
	var next Data
	if err := json.Unmarshal(old, &next); err != nil {
		return err
	}
	if err := f(&next); err != nil {
		return err
	}
	b, err := json.MarshalIndent(next, "", " ")
	if err != nil {
		return err
	}
	if s.path != "" {
		if err := s.write(append(b, '\n')); err != nil {
			return &SaveError{err}
		}
	}
	s.data.Store(&next)
	return nil
}

// SaveError means the file could not be written.
type SaveError struct{ Err error }

func (e *SaveError) Error() string { return "save: " + e.Err.Error() }

// write replaces the file in one step: a crash leaves the old or the new one.
func (s *Store) write(b []byte) error {
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
