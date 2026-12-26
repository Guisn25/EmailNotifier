package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const writeTimeout = 10 * time.Second

const (
	dialTimeout = 10 * time.Second
	maxLineLen  = 64 * 1024

	maxLiteralLen = 16 * 1024 * 1024
	maxLiterals   = 1024
)

// TLS connection that read IMAP lines
type Conn struct {
	raw         net.Conn      //write and closes
	r          *bufio.Reader //read in lines
  closeOnce   sync.Once
  closeErr    error
}

// Opens TLS connection to addr ("host:port")
func dial(ctx context.Context, addr string) (*Conn, error) {
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second},
	}
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("imap: dial %s: %w", addr, err)
	}
	return &Conn{
		raw: nc,
		r:   bufio.NewReaderSize(nc, maxLineLen),
	}, nil
}

// Sends lie followed by CRLF
func (c *Conn) WriteLine(line string) error {
	if strings.ContainsAny(line, "\r\n") {
		return errors.New("imap: line contains CR or LF")
	}
  c.raw.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := c.raw.Write([]byte(line + "\r\n")); err != nil {
		return fmt.Errorf("imap: write: %w", err)
	}
	return nil
}

// Reads one lie and returns without trailing CRLF
func (c *Conn) ReadLine() (string, error) {
	b, err := c.r.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return "", fmt.Errorf("imap: line linger than %d bytes", maxLineLen)
		}
		return "", fmt.Errorf("imap: read: %w", err)
	}
	if len(b) < 2 || b[len(b)-2] != '\r' {
		return "", errors.New("imap: line not terminated by CRLF")
	}
	return string(b[:len(b)-2]), nil
}

// Reads exactly n raw bytes
func (c *Conn) ReadLiteral(n int) ([]byte, error) {
	if n < 0 || n > maxLiteralLen {
		return nil, fmt.Errorf("imap: literal size %d out of range", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(c.r, buf); err != nil {
		return nil, fmt.Errorf("imap: read literal: %w", err)
	}
	return buf, nil
}

// Read one server response line. Literal's payloads are removed from the text and returned in order
func (c *Conn) ReadLogicalLine(charge func(n int) error) (string, [][]byte, error) {
	line, err := c.ReadLine()
	if err != nil {
		return "", nil, err
	}
	if err := charge(len(line)); err != nil {
		return "", nil, err
	}
	if !strings.HasPrefix(line, "* ") {
		return line, nil, nil
	}

	var text strings.Builder
	var lits [][]byte
	for {
		text.WriteString(line)
		n, ok := literalSize(line)
		if !ok {
			return text.String(), lits, nil
		}
		if len(lits) >= maxLiterals {
			return "", nil, errors.New("imap: too many literals in one response")
		}
		if err := charge(n); err != nil {
			return "", nil, err
		}
		data, err := c.ReadLiteral(n)
		if err != nil {
			return "", nil, err
		}
		lits = append(lits, data)
		if line, err = c.ReadLine(); err != nil {
			return "", nil, err
		}
		if err := charge(len(line)); err != nil {
			return "", nil, err
		}
	}
}

func (c *Conn) SetReadTimeout(d time.Duration) error {
  if d <= 0 {
    return c.raw.SetReadDeadline(time.Time{})
  }
  return c.raw.SetReadDeadline(time.Now().Add(d))
}

// Closes connection
func (c *Conn) Close() error {
  c.closeOnce.Do(func() { c.closeErr = c.raw.Close() })
	return c.closeErr
}

// Reports wheter line ends with "{n}"
func literalSize(line string) (int, bool) {
	if !strings.HasSuffix(line, "}") {
		return 0, false
	}
	i := strings.LastIndexByte(line, '{')
	if i < 0 {
		return 0, false
	}
	n, err := parseUint32(line[i+1 : len(line)-1])
	if err != nil {
		return 0, false
	}
	return int(n), true
}
