package watcher

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/Guisn25/EmailNotifier/internal/imap"
	"github.com/Guisn25/EmailNotifier/internal/store"
)

// What the watcher needs ofr the IMAP connection
type Session interface {
	Examine(name string) (*imap.Mailbox, error)
	UIDSearch(crit imap.SearchCriteria) ([]uint32, error)
	UIDFetchHeaders(uids []uint32) ([]imap.FetchedMessage, error)
	UIDFetchMessage(uid uint32, maxSize int) ([]byte, error)
	Idle(ctx context.Context) error
	Events() <-chan imap.Event
	Logout() error
	Close() error
}

var _ Session = (*imap.Client)(nil) //compile-time check

type StateStore interface {
	Load() (store.State, error)
	Save(store.State) error
}

type Message struct {
	UID    uint32
	Header []byte

	fetch func(maxSize int) ([]byte, error)
}

func NewMessage(uid uint32, header []byte, fetch func(maxSize int) ([]byte, error)) Message {
	return Message{UID: uid, Header: header, fetch: fetch}
}

type Handler func(ctx context.Context, m Message) error

type Config struct {
	Connect  func(ctx context.Context) (Session, error)
	Store    StateStore
	Handle   Handler
	StateKey string
	Mailbox  string

	IdleCycle  time.Duration
	BackoffMin time.Duration
	BackoffMax time.Duration
	Logger     *slog.Logger
}

type Watcher struct {
	cfg Config
}

func New(cfg Config) (*Watcher, error) {
	if cfg.Connect == nil || cfg.Store == nil || cfg.Handle == nil || cfg.StateKey == "" {
		return nil, errors.New("watcher: Connect, Store, Handle and StateKey are required")
	}
	if cfg.Mailbox == "" {
		cfg.Mailbox = "INBOX"
	}
	if cfg.IdleCycle <= 0 {
		cfg.IdleCycle = 5 * time.Minute
	}
	if cfg.BackoffMin <= 0 {
		cfg.BackoffMin = time.Second
	}
	if cfg.BackoffMax < cfg.BackoffMin {
		cfg.BackoffMax = max(cfg.BackoffMin, 5*time.Minute)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Watcher{cfg: cfg}, nil
}

type fatalError struct{ error }

func (e fatalError) Unwrap() error { return e.error }

// Watches the mailbox until ctx is cancelled or a fatal error occurs
func (w *Watcher) Run(ctx context.Context) error {
	bo := backoff{min: w.cfg.BackoffMin, max: w.cfg.BackoffMax}
	for {
		healthy, err := w.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var fe fatalError
		if errors.As(err, &fe) {
			return err
		}
		if healthy {
			bo.reset()
		}
		wait := bo.next()
		w.cfg.Logger.Warn("session ended, will reconnect", "error", err, "retry_in", wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil
		}
	}
}

// Downloads the raw message
func (m Message) FetchBody(maxSize int) ([]byte, error) {
	if m.fetch == nil {
		return nil, errors.New("watcher: message has no body source")
	}
	return m.fetch(maxSize)
}

// Runs one connection until it fails or ctx is cancelled
func (w *Watcher) session(ctx context.Context) (healthy bool, err error) {
	s, err := w.cfg.Connect(ctx)
	if err != nil {
		if isAuthFailure(err) {
			return false, fatalError{fmt.Errorf("credentials rejected: %w", err)}
		}
		return false, fmt.Errorf("connect: %w", err)
	}
	defer s.Close()

	st, err := w.start(s)
	if err != nil {
		return false, err
	}

	for ctx.Err() == nil {
		drain(s.Events())
		if err := w.catchUp(ctx, s, &st); err != nil {
			return healthy, err
		}
		healthy = true
		if err := w.idleOnce(ctx, s); err != nil {
			return healthy, err
		}
	}
	s.Logout()
	return healthy, nil
}

func isAuthFailure(err error) bool {
	var ce *imap.CommandError
	return errors.As(err, &ce) && strings.Contains(strings.ToUpper(ce.Text), "[AUTHENTICATIONFAILED]")
}

func (w *Watcher) start(s Session) (store.State, error) {
	mb, err := s.Examine(w.cfg.Mailbox)
	if err != nil {
		return store.State{}, err
	}
	st, err := w.cfg.Store.Load()
	if err != nil {
		return store.State{}, fatalError{err}
	}
	if st.Key == w.cfg.StateKey && st.UIDValidity == mb.UIDValidity {
		return st, nil
	}

	if mb.UIDNext == 0 {
		return store.State{}, errors.New("server did not report UIDNEXT")
	}
	w.cfg.Logger.Info("starting from the current end of the mailbox", "previous_uidvalidity", st.UIDValidity, "uidvalidity", mb.UIDValidity)
	st = store.State{Key: w.cfg.StateKey, UIDValidity: mb.UIDValidity, LastUID: mb.UIDNext - 1}
	if err := w.cfg.Store.Save(st); err != nil {
		return store.State{}, fatalError{err}
	}
	return st, nil
}

const fetchBatch = 100 //UIDs per FETCH

// Handles messages newer than st.LastUID
func (w *Watcher) catchUp(ctx context.Context, s Session, st *store.State) error {
	uids, err := s.UIDSearch(imap.SearchCriteria{MinUID: st.LastUID + 1})
	if err != nil {
		return err
	}
	slices.Sort(uids)

	for len(uids) > 0 {
		batch := uids[:min(len(uids), fetchBatch)]
		uids = uids[len(batch):]

		msgs, err := s.UIDFetchHeaders(batch)
		if err != nil {
			return err
		}
		byUID := make(map[uint32]imap.FetchedMessage, len(msgs))
		for _, m := range msgs {
			byUID[m.UID] = m
		}

		for _, uid := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			if m, ok := byUID[uid]; ok {
				var connErr error
				msg := Message{
					UID:    uid,
					Header: m.Header,
					fetch: func(maxSize int) ([]byte, error) {
						body, err := s.UIDFetchMessage(uid, maxSize)
						if isConnectionError(err) {
							connErr = err
						}
						return body, err
					},
				}
				if err := w.cfg.Handle(ctx, msg); err != nil {
					w.cfg.Logger.Error("handler failed; skipping message", "uid", uid, "error", err)
				}
				if connErr != nil {
					return connErr
				}
			}
			st.LastUID = uid
			if err := w.cfg.Store.Save(*st); err != nil {
				return fatalError{err}
			}
		}
	}
	return nil
}

// Reports if the connection failed or if the server just did not answer
func isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	var ce *imap.CommandError
	return !errors.As(err, &ce) &&
		!errors.Is(err, imap.ErrMessageTooLarge) &&
		!errors.Is(err, imap.ErrNoSuchMessage)
}

// idles until the cycle ends, ctx is cancelled or the server reports an event
func (w *Watcher) idleOnce(ctx context.Context, s Session) error {
	idleCtx, cancel := context.WithTimeout(ctx, w.cfg.IdleCycle)
	defer cancel()

	go func() {
		select {
		case <-s.Events():
			cancel()
		case <-idleCtx.Done():
		}
	}()
	return s.Idle(idleCtx)
}

// Discards pending events, non-blocking
func drain(ch <-chan imap.Event) {
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		default:
			return
		}
	}
}
