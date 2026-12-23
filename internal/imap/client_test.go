package imap

import(
  "bufio"
  "errors"
  "io"
  "strings"
  "testing"
)

//Return a Client connected to a fake server that runs in a goroutine with it's own reader and writer
func newTestClient(t *testing.T, serve func(r *bufio.Reader, w io.Writer)) *Client {
  t.Helper()
  conn, server := newTestConn(t)
  go serve(bufio.NewReader(server), server)
  return &Client{conn: conn}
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
