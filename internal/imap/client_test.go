package imap

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Return a Client connected to a fake server that runs in a goroutine with it's own reader and writer
func newTestClient(t *testing.T, serve func(r *bufio.Reader, w io.Writer)) *Client {
	t.Helper()
	conn, server := newTestConn(t)
	go serve(bufio.NewReader(server), server)
	return newClient(conn)
}

func TestExecute(t *testing.T) {
	tests := []struct {
		name         string
		reply        string //sent by fake server
		wantUntagged int
		wantText     string
		wantStatus   string //set when *CommandError is expected
		wantOtherErr bool   //set when any other error is expected
	}{
		{
			name:         "ok with untagged data",
			reply:        "* 3 EXISTS\r\nA0001 OK done\r\n",
			wantUntagged: 1,
			wantText:     "done",
		},
		{
			name:       "NO becomes CommandError",
			reply:      "A0001 NO [AUTHENTICATIONFAILED] denied\r\n",
			wantStatus: "NO",
		},
		{
			name:       "BAD becomes CommandError",
			reply:      "A0001 BAD syntax error\r\n",
			wantStatus: "BAD",
		},
		{
			name:         "continuation request is not supported yet",
			reply:        "+ send more\r\n",
			wantOtherErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
				if _, err := r.ReadString('\n'); err != nil {
					return
				}
				io.WriteString(w, tt.reply)
			})

			resp, err := c.Execute("NOOP")

			var ce *CommandError
			switch {
			case tt.wantStatus != "":
				if !errors.As(err, &ce) || ce.Status != tt.wantStatus {
					t.Fatalf("got err %v, want CommandError with status %s", err, tt.wantStatus)
				}
			case tt.wantOtherErr:
				if err == nil || errors.As(err, &ce) {
					t.Fatalf("got err %v, want a non-CommandError error", err)
				}
			default:
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(resp.Untagged) != tt.wantUntagged || resp.Text != tt.wantText {
					t.Errorf("got %d untagged and text %q, want %d and %q",
						len(resp.Untagged), resp.Text, tt.wantUntagged, tt.wantText)
				}
			}
		})
	}
}

func TestLoginQuotesArguments(t *testing.T) {
	got := make(chan string, 1)
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		line, _ := r.ReadString('\n')
		got <- line
		io.WriteString(w, "A0001 OK logged in\r\n")
	})

	if err := c.Login("user", `p"w\d`); err != nil {
		t.Fatal(err)
	}
	want := `A0001 LOGIN "user" "p\"w\\d"` + "\r\n"
	if line := <-got; line != want {
		t.Errorf("server received %q, want %q", line, want)
	}
}

func TestLoginErrorDoesNotLeakPassword(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n')
		io.WriteString(w, "A0001 NO [AUTHENTICATIONFAILED] denied\r\n")
	})

	err := c.Login("user", "s3cret-value")
	if err == nil {
		t.Fatal("expected login to fail")
	}
	if strings.Contains(err.Error(), "s3cret-value") {
		t.Errorf("error messages contains the password: %v", err)
	}
}

func TestUIDSearch(t *testing.T) {
	tests := []struct {
		name    string
		crit    SearchCriteria
		wantCmd string
		reply   string
		want    []uint32
	}{
		{"from only", SearchCriteria{From: "freedcamp"},
			`A0001 UID SEARCH FROM "freedcamp"`, "* SEARCH 4 9\r\n", []uint32{4, 9}},
		{"no criteria", SearchCriteria{},
			"A0001 UID SEARCH ALL", "* SEARCH 1 2\r\n", []uint32{1, 2}},
		{"min uid and from", SearchCriteria{From: "x", MinUID: 7},
			`A0001 UID SEARCH UID 7:* FROM "x"`, "* SEARCH 7 9\r\n", []uint32{7, 9}},
		{"N:* returns an old message", SearchCriteria{MinUID: 7},
			"A0001 UID SEARCH UID 7:*", "* SEARCH 6\r\n", nil},
		{"nothing found", SearchCriteria{From: "x"},
			`A0001 UID SEARCH FROM "x"`, "* SEARCH\r\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := make(chan string, 1)
			c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
				line, _ := r.ReadString('\n')
				sent <- strings.TrimSuffix(line, "\r\n")
				io.WriteString(w, tt.reply+"A0001 OK SEARCH completed\r\n")
			})
			c.st = stateSelected

			got, err := c.UIDSearch(tt.crit)
			if err != nil {
				t.Fatal(err)
			}
			if line := <-sent; line != tt.wantCmd {
				t.Errorf("server received %q, want %q", line, tt.wantCmd)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUIDFetchHeaders(t *testing.T) {
	hdr := "From: a@example.com\r\nSubject: hi\r\n\r\n"
	sent := make(chan string, 1)
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		line, _ := r.ReadString('\n')
		sent <- strings.TrimSuffix(line, "\r\n")
		fmt.Fprintf(w, "* 7 FETCH (UID 99 BODY[HEADER.FIELDS (FROM SUBJECT DATE)] {%d}\r\n%s)\r\n", len(hdr), hdr)
		io.WriteString(w, "A0001 OK Success\r\n")
	})
	c.st = stateSelected

	msgs, err := c.UIDFetchHeaders([]uint32{99, 120})
	if err != nil {
		t.Fatal(err)
	}
	wantCmd := "A0001 UID FETCH 99,120 (UID BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE AUTHENTICATION-RESULTS X-MAILER)])"
	if line := <-sent; line != wantCmd {
		t.Errorf("server received %q, want %q", line, wantCmd)
	}
	if len(msgs) != 1 || msgs[0].UID != 99 || string(msgs[0].Header) != hdr {
		t.Errorf("unexpected messages: %+v", msgs)
	}
}

func TestStateChecks(t *testing.T) {
	tests := []struct {
		name  string
		state state
		call  func(c *Client) error
	}{
		{"login when already authenticated", stateAuthenticated,
			func(c *Client) error { return c.Login("u", "p") }},
		{"examine before login", stateNotAuthenticated,
			func(c *Client) error { _, err := c.Examine("INBOX"); return err }},
		{"search before login", stateNotAuthenticated,
			func(c *Client) error { _, err := c.UIDSearch(SearchCriteria{}); return err }},
		{"search before examine", stateAuthenticated,
			func(c *Client) error { _, err := c.UIDSearch(SearchCriteria{}); return err }},
		{"fetch before examine(Headers)", stateAuthenticated,
			func(c *Client) error { _, err := c.UIDFetchHeaders([]uint32{1}); return err }},
		{"fetch before examine(Message)", stateAuthenticated,
			func(c *Client) error { _, err := c.UIDFetchMessage(1, 100); return err }},
		{"idle before examine", stateAuthenticated,
			func(c *Client) error { return c.Idle(context.Background()) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The fake server never answers: if the state check is missing,
			// the command goes out and the call fails with a timeout instead.
			c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {})
			c.st = tt.state

			if err := tt.call(c); !errors.Is(err, ErrWrongState) {
				t.Errorf("got err %v, want ErrWrongState", err)
			}
		})
	}
}

func TestFailedExamineDeselectsMailbox(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n')
		io.WriteString(w, "A0001 NO [NONEXISTENT] no such mailbox\r\n")
	})
	c.st = stateSelected

	if _, err := c.Examine("Nope"); err == nil {
		t.Fatal("expected examine to fail")
	}
	if c.st != stateAuthenticated {
		t.Errorf("state = %d, want stateAuthenticated (%d)", c.st, stateAuthenticated)
	}
}

func TestExecuteResponseBudget(t *testing.T) {
	tests := []struct {
		name    string
		limit   int
		send    func(w io.Writer)
		wantErr error
	}{
		{"literal larger than the budget", 100,
			// Only the marker is sent: the client must refuse before reading any payload.
			func(w io.Writer) { io.WriteString(w, "* 1 FETCH (BODY[TEXT] {5000}\r\n") },
			ErrResponseTooLarge},
		{"many small lines add up", 200,
			func(w io.Writer) {
				for i := 0; i < 100; i++ {
					io.WriteString(w, "* 1 EXISTS\r\n")
				}
			},
			ErrResponseTooLarge},
		{"within budget", 200,
			func(w io.Writer) { io.WriteString(w, "* 1 EXISTS\r\nA0001 OK done\r\n") },
			nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
				r.ReadString('\n')
				tt.send(w)
			})
			c.maxResponse = tt.limit

			_, err := c.Execute("NOOP")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if c.st != stateLogout {
					t.Errorf("state = %d, want stateLogout after an aborted response", c.st)
				}
				if _, err := c.Execute("NOOP"); err == nil {
					t.Error("connection is still usable after the budget was exceeded")
				}
			}
		})
	}
}

func TestUnsolicitedEvents(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		io.WriteString(w, "* 5 EXISTS\r\n* 2 EXPUNGE\r\n* 9 FETCH (FLAGS (\\Seen))\r\n* BYE shutting down\r\n")
	})
	want := []Event{
		{Kind: EventExists, N: 5},
		{Kind: EventExpunge, N: 2},
		{Kind: EventBye, Text: "shutting down"},
	}
	for i, exp := range want {
		select {
		case got := <-c.Events():
			if got != exp {
				t.Errorf("event %d = %+v, want %+v", i, got, exp)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("event %d: timed out", i)
		}
	}
}

func TestEventDuringCommandIsPublishedAndKept(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n')
		io.WriteString(w, "* 7 EXISTS\r\nA0001 OK done\r\n")
	})
	resp, err := c.Execute("NOOP")
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Untagged) != 1 {
		t.Errorf("response kept %d untagged lines, want 1", len(resp.Untagged))
	}
	select {
	case ev := <-c.Events():
		if ev != (Event{Kind: EventExists, N: 7}) {
			t.Errorf("event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event published for an EXISTS received during a command")
	}
}

func TestSlowConsumerDoesNotBlockReader(t *testing.T) {
	flood := strings.Repeat("* 1 EXISTS\r\n", 10*eventBuffer)
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		io.WriteString(w, flood) // nobody is reading Events()
		r.ReadString('\n')
		io.WriteString(w, "A0001 OK done\r\n")
	})
	if _, err := c.Execute("NOOP"); err != nil {
		t.Fatalf("Execute failed (reader blocked on the events channel?): %v", err)
	}
}

func TestEventsClosedWhenReaderStops(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		w.(io.Closer).Close() // the server hangs up
	})
	select {
	case _, ok := <-c.Events():
		if ok {
			t.Error("got an event, want a closed channel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("events channel was not closed")
	}
}

func TestExecuteWhenServerHangsUp(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n')    // the server reads the command...
		w.(io.Closer).Close() // ...and hangs up without replying
	})

	_, err1 := c.Execute("NOOP")
	if err1 == nil {
		t.Fatal("first Execute: expected an error, got nil")
	}
	if !errors.Is(err1, io.EOF) {
		t.Errorf("first Execute: err = %v, want it to wrap io.EOF", err1)
	}
	if c.st != stateLogout {
		t.Errorf("state = %d, want stateLogout", c.st)
	}

	_, err2 := c.Execute("NOOP")
	if err2 != err1 {
		t.Errorf("second Execute: err = %v, want the identical stored error %v", err2, err1)
	}

	select {
	case _, ok := <-c.Events():
		if ok {
			t.Error("got an event, want a closed channel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("events channel was not closed")
	}
}

func TestIdle(t *testing.T) {
	got := make(chan string, 2)
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		line, _ := r.ReadString('\n') // IDLE
		got <- line
		io.WriteString(w, "+ idling\r\n* 5 EXISTS\r\n")
		line, _ = r.ReadString('\n') // DONE, sent after the client cancels
		got <- line
		io.WriteString(w, "A0001 OK IDLE terminated\r\n")
	})
	c.st = stateSelected

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Idle(ctx) }()

	select {
	case ev := <-c.Events():
		if ev != (Event{Kind: EventExists, N: 5}) {
			t.Errorf("event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event received while idling")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Idle returned %v, want nil after a clean exit", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Idle did not return after cancel")
	}

	if line := <-got; line != "A0001 IDLE\r\n" {
		t.Errorf("first line = %q", line)
	}
	if line := <-got; line != "DONE\r\n" {
		t.Errorf("second line = %q, want the untagged DONE", line)
	}
	if c.st != stateSelected {
		t.Errorf("state = %d, want stateSelected", c.st)
	}
}

func TestIdleRefused(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n')
		io.WriteString(w, "A0001 NO [CANNOT] IDLE not allowed\r\n")
	})
	c.st = stateSelected

	err := c.Idle(context.Background())
	var ce *CommandError
	if !errors.As(err, &ce) || ce.Status != "NO" {
		t.Fatalf("err = %v, want a CommandError with status NO", err)
	}
	if c.st != stateSelected {
		t.Errorf("state = %d: a refused IDLE must not end the session", c.st)
	}
}

func TestIdleServerHangsUp(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n')
		io.WriteString(w, "+ idling\r\n* BYE going away\r\n")
		w.(io.Closer).Close()
	})
	c.st = stateSelected

	err := c.Idle(context.Background()) // never cancelled: it must end by itself
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want it to wrap io.EOF (not a deadline timeout)", err)
	}
	if c.st != stateLogout {
		t.Errorf("state = %d, want stateLogout", c.st)
	}
}

func TestExecuteTimesOut(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n') // reads the command and never answers
	})
	c.cmdTimeout = 100 * time.Millisecond

	start := time.Now()
	_, err := c.Execute("NOOP")
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("err = %v, want a deadline error", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("took %v to give up, want about the configured timeout", elapsed)
	}
	if c.st != stateLogout {
		t.Errorf("state = %d, want stateLogout", c.st)
	}
}

func TestIdleSurvivesQuietPeriod(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n') // IDLE
		io.WriteString(w, "+ idling\r\n")
		r.ReadString('\n') // DONE
		io.WriteString(w, "A0001 OK done\r\n")
	})
	c.st = stateSelected
	c.cmdTimeout = 100 * time.Millisecond

	// The idle period is four times longer than the command timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if err := c.Idle(ctx); err != nil {
		t.Fatalf("a quiet IDLE must not time out, got %v", err)
	}
}

func TestIdleDoneNotAnswered(t *testing.T) {
	c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
		r.ReadString('\n') // IDLE
		io.WriteString(w, "+ idling\r\n")
		r.ReadString('\n') // DONE, and then silence
	})
	c.st = stateSelected
	c.cmdTimeout = 100 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := c.Idle(ctx)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("err = %v, want a deadline error", err)
	}
}

func TestUIDFetchMessage(t *testing.T) {
	tests := []struct {
		name    string
		reply   string
		want    string
		wantErr error
	}{
		{"ok", "* 7 FETCH (UID 5 BODY[]<0> {5}\r\nhello)\r\n", "hello", nil},
		{"exactly at the limit", "* 7 FETCH (UID 5 BODY[]<0> {8}\r\n12345678)\r\n", "12345678", nil},
		{"one byte over the limit", "* 7 FETCH (UID 5 BODY[]<0> {9}\r\n123456789)\r\n", "", ErrMessageTooLarge},
		{"no FETCH data at all", "", "", ErrNoSuchMessage},
		{"reply is for another UID", "* 8 FETCH (UID 6 BODY[]<0> {5}\r\nhello)\r\n", "", ErrNoSuchMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := make(chan string, 1)
			c := newTestClient(t, func(r *bufio.Reader, w io.Writer) {
				line, _ := r.ReadString('\n')
				sent <- strings.TrimSuffix(line, "\r\n")
				io.WriteString(w, tt.reply+"A0001 OK done\r\n")
			})
			c.st = stateSelected

			got, err := c.UIDFetchMessage(5, 8)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if string(got) != tt.want {
				t.Errorf("body = %q, want %q", got, tt.want)
			}
			if line, want := <-sent, "A0001 UID FETCH 5 (UID BODY.PEEK[]<0.9>)"; line != want {
				t.Errorf("server received %q, want %q", line, want)
			}
		})
	}
}
