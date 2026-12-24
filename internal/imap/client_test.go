package imap

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

// Return a Client connected to a fake server that runs in a goroutine with it's own reader and writer
func newTestClient(t *testing.T, serve func(r *bufio.Reader, w io.Writer)) *Client {
	t.Helper()
	conn, server := newTestConn(t)
	go serve(bufio.NewReader(server), server)
	return &Client{conn: conn}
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
	wantCmd := "A0001 UID FETCH 99,120 (UID BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)])"
	if line := <-sent; line != wantCmd {
		t.Errorf("server received %q, want %q", line, wantCmd)
	}
	if len(msgs) != 1 || msgs[0].UID != 99 || string(msgs[0].Header) != hdr {
		t.Errorf("unexpected messages: %+v", msgs)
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
