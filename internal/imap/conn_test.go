package imap

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

// Returns a Conn wired to a in-memory pipe, plues the other end that plays the server
func newTestConn(t *testing.T) (*Conn, net.Conn) {
	t.Helper()
	cl, sv := net.Pipe()
	watchdog := time.AfterFunc(5*time.Second, func() {
    cl.Close()
    sv.Close()
  })
	t.Cleanup(func() {
		watchdog.Stop()
    cl.Close()
		sv.Close()
	})
	return &Conn{raw: cl, r: bufio.NewReaderSize(cl, maxLineLen)}, sv
}

func TestReadLine(t *testing.T) {
	tests := []struct {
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

func TestWriteLineAddsCRLF(t *testing.T) {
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

func TestWriteLineRejectsNewLines(t *testing.T) {
	c, _ := newTestConn(t)
	for _, line := range []string{"A1 NOOP\r\nA2 LOGOUT", "bad\n", "bad\r"} {
		if err := c.WriteLine(line); err == nil {
			t.Errorf("WriteLine(%q) succeeded, want an error", line)
		}
	}
}

func TestReadLogicalLine(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantLine string
		wantLits []string
		wantErr  bool
	}{
		{"no literal", "* 3 EXISTS\r\n", "* 3 EXISTS", nil, false},
		{"one literal", "* 1 FETCH (BODY[TEXT] {5}\r\nhello)\r\n",
			"* 1 FETCH (BODY[TEXT] {5})", []string{"hello"}, false},
		{"payload looks like protocol", "* 1 FETCH (BODY[TEXT] {9}\r\na\r\n{3}\r\nb)\r\n",
			"* 1 FETCH (BODY[TEXT] {9})", []string{"a\r\n{3}\r\nb"}, false},
		{"two literals", "* 1 FETCH (BODY[1] {2}\r\nab BODY[2] {2}\r\ncd)\r\n",
			"* 1 FETCH (BODY[1] {2} BODY[2] {2})", []string{"ab", "cd"}, false},
		{"tagged line is never a literal", "A0001 OK done {3}\r\n", "A0001 OK done {3}", nil, false},
		{"literal too large", "* 1 FETCH (BODY[TEXT] {999999999}\r\n", "", nil, true},
		{"connection ends inside literal", "* 1 FETCH (BODY[TEXT] {10}\r\nabc", "", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, server := newTestConn(t)
			go func() {
				server.Write([]byte(tt.input))
				server.Close() // lets the reader see EOF when data runs out
			}()

			line, lits, err := c.ReadLogicalLine((&budget{left: 1 << 20}).take)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %q", line)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if line != tt.wantLine {
				t.Errorf("line = %q, want %q", line, tt.wantLine)
			}
			if len(lits) != len(tt.wantLits) {
				t.Fatalf("got %d literals, want %d", len(lits), len(tt.wantLits))
			}
			for i := range lits {
				if string(lits[i]) != tt.wantLits[i] {
					t.Errorf("literal %d = %q, want %q", i, lits[i], tt.wantLits[i])
				}
			}
		})
	}
}
