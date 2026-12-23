package imap

import(
  "bufio"
  "net"
  "strings"
  "testing"
  "time"
)

//Returns a Conn wired to a in-memory pipe, plues the other end that plays the server
func newTestConn(t *testing.T) (*Conn, net.Conn){
  t.Helper()
  cl, sv := net.Pipe()
  deadline := time.Now().Add(2 * time.Second)
  cl.SetDeadline(deadline)
  sv.SetDeadline(deadline)
  t.Cleanup(func(){
    cl.Close()
    sv.Close()
  })
  return &Conn{raw: cl, r: bufio.NewReaderSize(cl, maxLineLen)}, sv
}

func TestReadLine(t *testing.T){
  tests := []struct{
    name    string
    input   string
    want    string
    wantErr bool
  }{
    {"plain line", "* OK hello\r\n", "* OK hello", false},
		{"empty line", "\r\n", "", false},
		{"bare LF is rejected", "* OK hello\n", "", true},
		{"line over the limit", strings.Repeat("x", maxLineLen+10) + "\r\n", "", true},
  }
  for _, tt := range tests {
    t.Run(tt.name, func(t *testing.T) {
      c, server := newTestConn(t)
      go server.Write([]byte(tt.input)) //blocks until client reads

      got, err := c.ReadLine()
      if tt.wantErr {
        if err == nil {
          t.Fatalf("expected an error, got %q", got)
        }
        return
      }
      if err != nil {
        t.Fatalf("unexpected error: %v", err)
      }
      if got != tt.want {
        t.Errorf("got %q, want %q", got, tt.want)
      }
    })
  }
}

func TestWriteLineAddsCRLF(t *testing.T){
  c, server := newTestConn(t)
  go c.WriteLine("A0001 NOOP")

  buf := make([]byte, 64)
  n, err := server.Read(buf)
  if err != nil {
    t.Fatal(err)
  }
  if got, want := string(buf[:n]), "A0001 NOOP\r\n"; got != want {
    t.Errorf("server received %q, want %q", got, want)
  }
}

func TestWriteLineRejectsNewLines(t *testing.T){
  c, _ := newTestConn(t)
  for _, line := range []string{"A1 NOOP\r\nA2 LOGOUT", "bad\n", "bad\r"} {
    if err := c.WriteLine(line); err == nil {
      t.Errorf("WriteLine(%q) succeeded, want an error", line)
    }
  }
}
