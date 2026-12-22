package imap 

import (
  "bufio"
  "context"
  "crypto/tls"
  "errors"
  "fmt"
  "net"
  "strings"
  "time"
)

const(
  dialTimeout = 10*time.Second
  maxLineLen  = 64*1024
)

//TLS connection that read IMAP lines
type Conn struct{
  raw net.Conn      //write and closes
  r  *bufio.Reader  //read in lines
}
// Opens TLS connection to addr ("host:port")
func Dial(ctx context.Context, addr string) (*Conn, error){
  d := &tls.Dialer{
    NetDialer: &net.Dialer{Timeout: dialTimeout},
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
//Sends lie followed by CRLF
func (c *Conn) WriteLine(line string) error {
  if strings.ContainsAny(line, "\r\n"){
    return errors.New("imap: line contains CR or LF")
  }
  if _, err := c.raw.Write([]byte(line + "\r\n")); err != nil {
    return fmt.Errorf("imap: write: %w", err)
  }
  return nil
}
//Reads one lie and returns without trailing CRLF
func (c *Conn) ReadLine() (string, error){
  b, err := c.r.ReadSlice('\n')
  if err != nil {
    if errors.Is(err, bufio.ErrBufferFull){
      return "", fmt.Errorf("imap: line linger than %d bytes", maxLineLen)
    }
    return "", fmt.Errorf("imap: read: %w", err)
  }
  if len(b) < 2 || b[len(b)-2] != '\r' {
    return "", errors.New("imap: line not terminated by CRLF")
  }
  return string(b[:len(b)-2]), nil
}
//Closes connection
func (c *Conn) Close() error {
  return c.raw.Close()
}
