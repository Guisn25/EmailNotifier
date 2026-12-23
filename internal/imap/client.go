package imap

import (
	"context"
	"fmt"
	"strings"
)

// Speaks IMAP over Conn
type Client struct {
	conn *Conn
	tags tagGen
}

// Connects to addr, reads greeting and returns Client
func Dial(ctx context.Context, addr string) (*Client, error) {
	conn, err := dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	greeting, err := conn.ReadLine()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("imap: reading greeting: %w", err)
	}
	if !strings.HasPrefix(greeting, "* OK") {
		conn.Close()
		return nil, fmt.Errorf("imap: unexpected greeting: %q", greeting)
	}
	return &Client{conn: conn}, nil
}

// Closes connection without goodbye
func (c *Client) Close() error {
	return c.conn.Close()
}

// Sends command and read line until tagged completion
func (c *Client) Execute(command string) (*Response, error) {
	tag := c.tags.Next()
	if err := c.conn.WriteLine(tag + " " + command); err != nil {
		return nil, err
	}

	resp := &Response{}
	for {
		line, err := c.conn.ReadLine()
		if err != nil {
			return nil, err
		}
		if status, text, ok := parseTagged(line, tag); ok {
			if status != "OK" {
				return nil, &CommandError{Status: status, Text: text}
			}
			resp.Text = text
			return resp, nil
		}
		if strings.HasPrefix(line, "* ") {
			resp.Untagged = append(resp.Untagged, line)
			continue
		}
		return nil, fmt.Errorf("imap: unexpected line from server: %q", line)
	}
}

// Autheticates with LOGIN command(safe with TLS)
func (c *Client) Login(user, password string) error {
	_, err := c.Execute("LOGIN " + quote(user) + " " + quote(password))
	if err != nil {
		return fmt.Errorf("imap: login: %w", err)
	}
	return nil
}

// Ends connection properly
func (c *Client) Logout() error {
	_, err := c.Execute("LOGOUT")
	closeErr := c.conn.Close()
	if err != nil {
		return fmt.Errorf("imap: logout: %w", err)
	}
	return closeErr
}

// Opens a mailbox as read-only
func (c *Client) Examine(name string) (*Mailbox, error) {
	resp, err := c.Execute("EXAMINE " + quote(name))
	if err != nil {
		return nil, fmt.Errorf("imap: examine %q: %w", name, err)
	}
	return parseMailbox(name, resp)
}

// Formats s as IMAP quoted string
func quote(s string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
	return `"` + escaped + `"`
}
