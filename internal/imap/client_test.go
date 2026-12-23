package imap

import(
  "bufio"
  "errors"
  "io"
  "strings"
  "slices"
  "testing"
)

//Return a Client connected to a fake server that runs in a goroutine with it's own reader and writer
func newTestClient(t *testing.T, serve func(r *bufio.Reader, w io.Writer), startingState ...state) *Client {
  t.Helper()
  conn, server := newTestConn(t)
  go serve(bufio.NewReader(server), server)
  startSt := state(0)
  if startingState != nil {
    startSt = startingState[0]
  }
  return &Client{conn: conn, st: startSt}
}

func TestExecute(t *testing.T){
  tests := []struct{
    name          string
    reply         string //sent by fake server
    wantUntagged  int
    wantText      string
    wantStatus    string //set when *CommandError is expected
    wantOtherErr  bool   //set when any other error is expected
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
      switch{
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

func TestLoginQuotesArguments(t *testing.T){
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

func TestLoginErrorDoesNotLeakPassword(t *testing.T){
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
		want  []uint32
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
			}, stateSelected)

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
