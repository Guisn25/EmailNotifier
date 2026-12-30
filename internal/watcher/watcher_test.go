package watcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
  "strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Guisn25/EmailNotifier/internal/imap"
	"github.com/Guisn25/EmailNotifier/internal/store"
)

// fakeSession is an in-memory mailbox implementing Session.
type fakeSession struct {
	mu      sync.Mutex
	mailbox imap.Mailbox
	msgs    map[uint32][]byte
	events  chan imap.Event
	onIdle  func(ctx context.Context) error // nil: block until ctx is done

  fetchErr error
}

var _ Session = (*fakeSession)(nil)

func newFakeSession(validity, uidNext uint32, uids ...uint32) *fakeSession {
	f := &fakeSession{
		mailbox: imap.Mailbox{Name: "INBOX", UIDValidity: validity, UIDNext: uidNext},
		msgs:    map[uint32][]byte{},
		events:  make(chan imap.Event, 8),
	}
	for _, u := range uids {
		f.msgs[u] = []byte(fmt.Sprintf("Subject: message %d\r\n\r\n", u))
	}
	return f
}

func (f *fakeSession) Examine(string) (*imap.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mb := f.mailbox
	return &mb, nil
}

func (f *fakeSession) UIDSearch(c imap.SearchCriteria) ([]uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []uint32
	for u := range f.msgs { // map order is random on purpose: the watcher must sort
		if u >= c.MinUID {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *fakeSession) UIDFetchHeaders(uids []uint32) ([]imap.FetchedMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []imap.FetchedMessage
	for _, u := range uids {
		if h, ok := f.msgs[u]; ok {
			out = append(out, imap.FetchedMessage{UID: u, Header: h})
		}
	}
	return out, nil
}

func (f *fakeSession) UIDFetchMessage(uid uint32, maxSize int) ([]byte, error) {
  f.mu.Lock()
  defer f.mu.Unlock()
  if f.fetchErr != nil {
    return nil, f.fetchErr
  }
  h, ok := f.msgs[uid]
  if !ok {
    return nil, imap.ErrNoSuchMessage
  }
  return append(slices.Clone(h), fmt.Sprintf("body of %d", uid)...), nil
}

func (f *fakeSession) Idle(ctx context.Context) error {
	if f.onIdle != nil {
		return f.onIdle(ctx)
	}
	<-ctx.Done()
	return nil
}

func (f *fakeSession) Events() <-chan imap.Event { return f.events }
func (f *fakeSession) Logout() error             { return nil }
func (f *fakeSession) Close() error              { return nil }

// deliver adds a message and announces it, like a real server would.
func (f *fakeSession) deliver(uid uint32) {
	f.mu.Lock()
	f.msgs[uid] = []byte(fmt.Sprintf("Subject: message %d\r\n\r\n", uid))
	f.mailbox.UIDNext = uid + 1
	f.mu.Unlock()
	f.events <- imap.Event{Kind: imap.EventExists, N: uid}
}

type memStore struct {
	mu sync.Mutex
	st store.State
}

func (m *memStore) Load() (store.State, error) { m.mu.Lock(); defer m.mu.Unlock(); return m.st, nil }
func (m *memStore) Save(s store.State) error   { m.mu.Lock(); defer m.mu.Unlock(); m.st = s; return nil }
func (m *memStore) get() store.State           { st, _ := m.Load(); return st }

type recorder struct {
	mu   sync.Mutex
	uids []uint32
}

func (r *recorder) handle(ctx context.Context, m Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.uids = append(r.uids, m.UID)
	return nil
}

func (r *recorder) got() []uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.uids)
}

func testConfig(s Session, st StateStore, h Handler) Config {
	return Config{
		Connect:    func(context.Context) (Session, error) { return s, nil },
		Store:      st,
		Handle:     h,
		StateKey:   "k",
		IdleCycle:  time.Minute,
		BackoffMin: time.Millisecond,
		BackoffMax: 5 * time.Millisecond,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func startWatcher(t *testing.T, cfg Config, f *fakeSession) (stop func()) {
	t.Helper()
	idling := make(chan struct{})
	var once sync.Once
	f.onIdle = func(ctx context.Context) error {
		once.Do(func() { close(idling) })
		<-ctx.Done()
		return nil
	}

	w, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel) // safety net if the test fails before calling stop
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	select {
	case <-idling:
	case err := <-done:
		t.Fatalf("Run ended before reaching IDLE: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("watcher never reached IDLE")
	}

	return func() {
		t.Helper()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run returned %v on shutdown, want nil", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not stop after cancel")
		}
	}
}

// runUntilIdle starts the watcher, waits for IDLE, and shuts it down.
func runUntilIdle(t *testing.T, cfg Config, f *fakeSession) {
	t.Helper()
	stop := startWatcher(t, cfg, f)
	stop()
}

// waitFor polls cond until it is true, failing the test after 2 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFirstRunStartsFromNowWithoutNotifying(t *testing.T) {
	f := newFakeSession(3, 6, 1, 2, 3, 4, 5)
	st, rec := &memStore{}, &recorder{}
	runUntilIdle(t, testConfig(f, st, rec.handle), f)

	if got := rec.got(); len(got) != 0 {
		t.Errorf("notified about old mail: %v", got)
	}
	if want := (store.State{Key: "k", UIDValidity: 3, LastUID: 5}); st.get() != want {
		t.Errorf("state = %+v, want %+v", st.get(), want)
	}
}

func TestCatchUpNotifiesMissedMessagesInOrder(t *testing.T) {
	f := newFakeSession(3, 6, 1, 2, 3, 4, 5)
	st := &memStore{st: store.State{Key: "k", UIDValidity: 3, LastUID: 2}}
	rec := &recorder{}
	runUntilIdle(t, testConfig(f, st, rec.handle), f)

	if got, want := rec.got(), []uint32{3, 4, 5}; !slices.Equal(got, want) {
		t.Errorf("handled %v, want %v", got, want)
	}
	if got := st.get().LastUID; got != 5 {
		t.Errorf("LastUID = %d, want 5", got)
	}
}

func TestReconnectsAfterSessionFailure(t *testing.T) {
	var connects atomic.Int32
	bad := newFakeSession(3, 1)
	bad.onIdle = func(ctx context.Context) error { return errors.New("connection reset") }
	good := newFakeSession(3, 1)

	cfg := testConfig(good, &memStore{}, (&recorder{}).handle)
	cfg.Connect = func(context.Context) (Session, error) {
		if connects.Add(1) == 1 {
			return bad, nil
		}
		return good, nil
	}
	runUntilIdle(t, cfg, good)

	if n := connects.Load(); n != 2 {
		t.Errorf("Connect called %d times, want 2 (one failure, one reconnect)", n)
	}
}

// Exercise 1: the server renumbered the mailbox (UIDVALIDITY changed), so the
// saved position is meaningless and must not cause a flood of notifications.
func TestUIDValidityChangeRestartsFromNow(t *testing.T) {
	f := newFakeSession(3, 6, 1, 2, 3, 4, 5)                               // the server now reports UIDVALIDITY 3
	st := &memStore{st: store.State{Key: "k", UIDValidity: 2, LastUID: 1}} // saved under the old one
	rec := &recorder{}
	runUntilIdle(t, testConfig(f, st, rec.handle), f)

	if got := rec.got(); len(got) != 0 {
		t.Errorf("notified about old mail after a UIDVALIDITY change: %v", got)
	}
	if want := (store.State{Key: "k", UIDValidity: 3, LastUID: 5}); st.get() != want {
		t.Errorf("state = %+v, want %+v", st.get(), want)
	}
}

// Exercise 2: rejected credentials must stop the watcher, not be retried.
func TestAuthFailureIsFatal(t *testing.T) {
	var connects atomic.Int32
	cfg := testConfig(nil, &memStore{}, (&recorder{}).handle)
	cfg.Connect = func(context.Context) (Session, error) {
		connects.Add(1)
		cause := &imap.CommandError{Status: "NO", Text: "[AUTHENTICATIONFAILED] Invalid credentials"}
		return nil, fmt.Errorf("login: %w", cause)
	}
	w, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // if the watcher wrongly keeps retrying, this stops it
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run returned nil, want a fatal error")
		}
		var ce *imap.CommandError
		if !errors.As(err, &ce) {
			t.Errorf("error does not wrap the CommandError: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run kept retrying instead of stopping")
	}
	if n := connects.Load(); n != 1 {
		t.Errorf("Connect called %d times, want exactly 1", n)
	}
}

// Exercise 3: an event during IDLE must wake the watcher immediately,
// without waiting for the idle cycle (one minute in the test config) to end.
func TestEventWakesIdleAndTriggersCatchUp(t *testing.T) {
	f := newFakeSession(3, 6, 1, 2, 3, 4, 5)
	st := &memStore{st: store.State{Key: "k", UIDValidity: 3, LastUID: 5}} // nothing missed
	rec := &recorder{}

	stop := startWatcher(t, testConfig(f, st, rec.handle), f)
	if got := rec.got(); len(got) != 0 {
		t.Fatalf("unexpected notifications before any new mail: %v", got)
	}

	f.deliver(6) // adds message 6 and sends an EXISTS event

	waitFor(t, "the new message to be handled", func() bool { return len(rec.got()) > 0 })
	if got, want := rec.got(), []uint32{6}; !slices.Equal(got, want) {
		t.Errorf("handled %v, want %v", got, want)
	}
	waitFor(t, "LastUID to be saved", func() bool { return st.get().LastUID == 6 })
	stop()
}

func TestHandlerCanFetchBody(t *testing.T) {
	f := newFakeSession(3, 3, 1, 2)
	st := &memStore{st: store.State{Key: "k", UIDValidity: 3, LastUID: 0}}
	var bodies []string // only the watcher goroutine writes; we read after Run has stopped
	handle := func(ctx context.Context, m Message) error {
		body, err := m.FetchBody(1 << 20)
		if err != nil {
			return err
		}
		bodies = append(bodies, string(body))
		return nil
	}
	runUntilIdle(t, testConfig(f, st, handle), f)

	if len(bodies) != 2 || !strings.HasSuffix(bodies[0], "body of 1") || !strings.HasSuffix(bodies[1], "body of 2") {
		t.Errorf("bodies = %q", bodies)
	}
}

func TestConnectionErrorWhileFetchingBodyIsRetriedAfterReconnect(t *testing.T) {
	bad := newFakeSession(3, 3, 1, 2)
	bad.fetchErr = errors.New("connection reset by peer")
	good := newFakeSession(3, 3, 1, 2)
	st := &memStore{st: store.State{Key: "k", UIDValidity: 3, LastUID: 0}}

	var mu sync.Mutex
	var done []uint32
	handle := func(ctx context.Context, m Message) error {
		if _, err := m.FetchBody(1 << 20); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		done = append(done, m.UID)
		return nil
	}

	var connects atomic.Int32
	cfg := testConfig(good, st, handle)
	cfg.Connect = func(context.Context) (Session, error) {
		if connects.Add(1) == 1 {
			return bad, nil
		}
		return good, nil
	}
	runUntilIdle(t, cfg, good)

	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(done, []uint32{1, 2}) {
		t.Errorf("handled %v after reconnecting, want [1 2]: messages were lost", done)
	}
	if got := st.get().LastUID; got != 2 {
		t.Errorf("LastUID = %d, want 2", got)
	}
}
