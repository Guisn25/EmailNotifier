package notify

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

const testWindow = 40 * time.Millisecond

type recorder struct {
	mu   sync.Mutex
	msgs []Message
}

func (r *recorder) send(ctx context.Context, m Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
	return nil
}

func (r *recorder) all() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Message(nil), r.msgs...)
}

func newTestBatcher() (*Batcher, *recorder) {
	r := &recorder{}
	return NewBatcher(testWindow, r.send, slog.New(slog.NewTextHandler(io.Discard, nil))), r
}

func waitForCount(t *testing.T, r *recorder, n int) []Message {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := r.all(); len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d messages, have %d", n, len(r.all()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFirstMessageIsDeliveredImmediately(t *testing.T) {
	b, r := newTestBatcher()
	defer b.Close()
	b.Send(context.Background(), Message{Title: "one"})
	if got := r.all(); len(got) != 1 || got[0].Title != "one" {
		t.Errorf("got %+v, want the message delivered synchronously", got)
	}
}

func TestBurstIsMergedPerProject(t *testing.T) {
	b, r := newTestBatcher()
	defer b.Close()
	ctx := context.Background()
	b.Send(ctx, Message{Project: "P", Title: "first"}) // immediate
	b.Send(ctx, Message{Project: "P", Title: "second"})
	b.Send(ctx, Message{Project: "P", Title: "third"})
	b.Send(ctx, Message{Project: "Q", Title: "other project"})

	got := waitForCount(t, r, 3)
	if got[0].Title != "first" {
		t.Errorf("first delivery = %+v", got[0])
	}
	merged := got[1]
	if merged.Project != "P" || merged.Title != "2 new notifications" ||
		len(merged.Lines) != 2 || merged.Lines[0] != "second" || merged.Lines[1] != "third" {
		t.Errorf("merged message = %+v", merged)
	}
	if got[2].Project != "Q" || got[2].Title != "other project" {
		t.Errorf("single message of another project = %+v, want it unchanged", got[2])
	}
}

func TestLongBurstListsOnlyAFewTitles(t *testing.T) {
	b, r := newTestBatcher()
	defer b.Close()
	ctx := context.Background()
	b.Send(ctx, Message{Project: "P", Title: "t0"})
	for i := 1; i <= 10; i++ {
		b.Send(ctx, Message{Project: "P", Title: "t"})
	}
	merged := waitForCount(t, r, 2)[1]
	if merged.Title != "10 new notifications" || len(merged.Lines) != maxMergedLines+1 {
		t.Errorf("merged = %+v, want a count, %d titles and a '(+N more)' line", merged, maxMergedLines)
	}
}

func TestQuietPeriodResetsToImmediateDelivery(t *testing.T) {
	b, r := newTestBatcher()
	defer b.Close()
	ctx := context.Background()
	b.Send(ctx, Message{Title: "one"})
	time.Sleep(4 * testWindow) // a whole quiet window passes
	b.Send(ctx, Message{Title: "two"})
	if got := r.all(); len(got) != 2 {
		t.Errorf("got %d messages, want the second delivered immediately", len(got))
	}
}

func TestCloseDeliversWhatIsPending(t *testing.T) {
	b, r := newTestBatcher()
	ctx := context.Background()
	b.Send(ctx, Message{Project: "P", Title: "one"})
	b.Send(ctx, Message{Project: "P", Title: "two"})
	b.Close()
	if got := r.all(); len(got) != 2 {
		t.Fatalf("got %d messages after Close, want 2", len(got))
	}
	time.Sleep(3 * testWindow)
	if got := r.all(); len(got) != 2 {
		t.Errorf("got %d messages later, want no duplicates from the timer", len(got))
	}
	b.Send(ctx, Message{Title: "after close"})
	if got := r.all(); len(got) != 3 {
		t.Errorf("a message sent after Close should pass straight through")
	}
}

func TestManyProjectsAreCapped(t *testing.T) {
	b, r := newTestBatcher()
	defer b.Close()
	ctx := context.Background()
	b.Send(ctx, Message{Project: "first", Title: "x"}) // immediate
	for i := 0; i < 12; i++ {
		b.Send(ctx, Message{Project: string(rune('A' + i)), Title: "x"})
	}
	got := waitForCount(t, r, 1+maxPerFlush)
	last := got[len(got)-1]
	if last.Project != "" || last.Title != "8 more notifications in other projects" {
		t.Errorf("last message = %+v, want a summary of the 8 hidden ones", last)
	}
	time.Sleep(3 * testWindow)
	if n := len(r.all()); n != 1+maxPerFlush {
		t.Errorf("delivered %d messages, want %d", n, 1+maxPerFlush)
	}
}
