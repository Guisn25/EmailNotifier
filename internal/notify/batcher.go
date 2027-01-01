package notify

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	maxMergedLines = 3
	maxPerFlush    = 5
	maxGroups      = 50
)

type Batcher struct {
	window time.Duration
	next   Sender
	logger *slog.Logger

	mu       sync.Mutex
	cooling  bool
	closed   bool
	timer    *time.Timer
	order    []string
	groups   map[string]*group
	overflow int
}

type group struct {
	first  Message
	count  int
	titles []string
}

func NewBatcher(window time.Duration, next Sender, logger *slog.Logger) *Batcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Batcher{window: window, next: next, logger: logger, groups: map[string]*group{}}
}

func (b *Batcher) Send(ctx context.Context, m Message) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return b.next(ctx, m)
	}
	if !b.cooling {
		b.cooling = true
		b.timer = time.AfterFunc(b.window, b.tick)
		b.mu.Unlock()
		return b.next(ctx, m)
	}
	b.add(m)
	b.mu.Unlock()
	return nil
}

func (b *Batcher) add(m Message) {
	g, ok := b.groups[m.Project]
	if !ok {
		if len(b.groups) >= maxGroups {
			b.overflow++
			return
		}
		g = &group{first: m}
		b.groups[m.Project] = g
		b.order = append(b.order, m.Project)
	}
	g.count++
	if len(g.titles) < maxMergedLines {
		g.titles = append(g.titles, m.Title)
	}
}

func (b *Batcher) tick() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	msgs := b.take()
	if len(msgs) == 0 {
		b.cooling = false
		b.mu.Unlock()

		return
	}
	b.timer = time.AfterFunc(b.window, b.tick)
	b.mu.Unlock()
	b.deliver(msgs)
}

func (b *Batcher) take() []Message {
	var out []Message
	for _, key := range b.order {
		out = append(out, b.groups[key].message())
	}
	extra := b.overflow
	if len(out) > maxPerFlush {
		for _, key := range b.order[maxPerFlush-1:] {
			extra += b.groups[key].count
		}
		out = out[:maxPerFlush-1]
	}
	if extra > 0 {
		out = append(out, Message{Title: fmt.Sprintf("%d more notifications in other projects", extra)})
	}
	b.order, b.groups, b.overflow = nil, map[string]*group{}, 0
	return out
}

func (g *group) message() Message {
	if g.count == 1 {
		return g.first
	}
	m := Message{Project: g.first.Project, Title: fmt.Sprintf("%d new notifications", g.count)}
	m.Lines = append(m.Lines, g.titles...)
	if more := g.count - len(g.titles); more > 0 {
		m.Lines = append(m.Lines, fmt.Sprintf("(+%d more)", more))
	}
	return m
}

func (b *Batcher) deliver(msgs []Message) {
	for _, m := range msgs {
		if err := b.next(context.Background(), m); err != nil {
			b.logger.Error("could not show a notification", "error", err)
		}
	}
}

func (b *Batcher) Close() {
	b.mu.Lock()
	b.closed = true
	if b.timer != nil {
		b.timer.Stop()
	}
	msgs := b.take()
	b.mu.Unlock()
	b.deliver(msgs)
}
