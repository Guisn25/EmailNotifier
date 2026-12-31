package pipeline

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/Guisn25/EmailNotifier/internal/filter"
	"github.com/Guisn25/EmailNotifier/internal/imap"
	"github.com/Guisn25/EmailNotifier/internal/mail"
	"github.com/Guisn25/EmailNotifier/internal/watcher"
)

type Sink func(ctx context.Context, n filter.Notification) error

type Config struct {
	TrustedDomains  []string
	Sink            Sink
	MaxMessageBytes int
	Logger          *slog.Logger
}

type pipeline struct {
	cfg Config
}

// Returns the watcher.Handler that runs the whole chan for a new message
func New(cfg Config) (watcher.Handler, error) {
	if len(cfg.TrustedDomains) == 0 || cfg.Sink == nil {
		return nil, errors.New("pipeline: TrustedDomains and Sink are required")
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = 2 << 20
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	p := &pipeline{cfg: cfg}
	return p.handle, nil
}

func (p *pipeline) handle(ctx context.Context, m watcher.Message) error {
	h, err := mail.ParseHeaders(m.Header)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(p.cfg.TrustedDomains, func(d string) bool { return filter.SentBy(h, d) }) {
		return nil
	}
	subject := h.Get("Subject")

	raw, err := m.FetchBody(p.cfg.MaxMessageBytes)
	switch {
	case errors.Is(err, imap.ErrNoSuchMessage):
		return nil
	case errors.Is(err, imap.ErrMessageTooLarge):
		p.cfg.Logger.Warn("message too large; using the subject only", "uid", m.UID)
		return p.send(ctx, filter.Classify(subject, ""))
	case err != nil:
		return err
	}

	htmlBody := ""
	if msg, err := mail.ParseMessage(raw); err != nil {
		p.cfg.Logger.Warn("could not decide the body; using the subject only", "uid", m.UID, "error", err)
	} else {
		htmlBody = msg.HTML
	}
	return p.send(ctx, filter.Classify(subject, htmlBody))
}

func (p *pipeline) send(ctx context.Context, ns []filter.Notification) error {
	var errs []error
	for _, n := range ns {
		if err := p.cfg.Sink(ctx, n); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
