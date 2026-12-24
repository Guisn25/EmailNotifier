package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type state int

const (
	stateNotAuthenticated state = iota
	stateAuthenticated
	stateSelected
	stateLogout
)

const defaultMaxResponse = 64 << 20 //64 MiB

var stateNames = [...]string{"NotAuthenticated", "Authenticated", "Selected", "Logout"}

func (st state) String() string {
	if st < 0 || int(st) >= len(stateNames) {
		return fmt.Sprintf("Status(%d)", int(st))
	}
	return stateNames[st]
}

// Speaks IMAP over Conn
type Client struct {
	conn        *Conn
	tags        tagGen
	st          state
	maxResponse int
}

// Describes a UID SEARCH query
type SearchCriteria struct {
	From   string
	MinUID uint32
}

// Number of bytes a single command's response has left
type budget struct {
	left int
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
	b := &budget{left: c.responseLimit()}
	if err := c.conn.WriteLine(tag + " " + command); err != nil {
		return nil, err
	}

	resp := &Response{}
	for {
		line, lits, err := c.conn.ReadLogicalLine(b)
		if err != nil {
			c.abort()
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
			resp.Untagged = append(resp.Untagged, Untagged{Line: line, Literals: lits})
			continue
		}
		return nil, fmt.Errorf("imap: unexpected line from server: %q", line)
	}
}

// Autheticates with LOGIN command(safe with TLS)
func (c *Client) Login(user, password string) error {
	if err := c.requireState(stateNotAuthenticated); err != nil {
		return fmt.Errorf("imap: login: %w", err)
	}

	_, err := c.Execute("LOGIN " + quote(user) + " " + quote(password))
	if err != nil {
		return fmt.Errorf("imap: login: %w", err)
	}
	c.st = stateAuthenticated
	return nil
}

// Ends connection properly
func (c *Client) Logout() error {
	c.st = stateLogout
	_, err := c.Execute("LOGOUT")
	closeErr := c.conn.Close()
	if err != nil {
		return fmt.Errorf("imap: logout: %w", err)
	}
	return closeErr
}

// Opens a mailbox as read-only
func (c *Client) Examine(name string) (*Mailbox, error) {
	if err := c.requireState(stateAuthenticated, stateSelected); err != nil {
		return nil, fmt.Errorf("imap: examine: %w", err)
	}
	resp, err := c.Execute("EXAMINE " + quote(name))
	if err != nil {
		if c.st == stateSelected {
			c.st = stateAuthenticated
		}
		return nil, fmt.Errorf("imap: examine %q: %w", name, err)
	}
	c.st = stateSelected
	return parseMailbox(name, resp)
}

// Renders the criteria as IMAP search keys
func (s SearchCriteria) args() string {
	var parts []string
	if s.MinUID > 0 {
		parts = append(parts, fmt.Sprintf("UID %d:*", s.MinUID))
	}
	if s.From != "" {
		parts = append(parts, "FROM "+quote(s.From))
	}
	if len(parts) == 0 {
		return "ALL"
	}
	return strings.Join(parts, " ")
}

// Returns the UIDs of messages in the selected mailbox that match crit
func (c *Client) UIDSearch(crit SearchCriteria) ([]uint32, error) {
	if err := c.requireState(stateSelected); err != nil {
		return nil, fmt.Errorf("imap: UIDSearch: %w", err)
	}
	resp, err := c.Execute("UID SEARCH " + crit.args())
	if err != nil {
		return nil, fmt.Errorf("imap: uid search: %w", err)
	}
	uids, err := parseSearch(resp)
	if err != nil {
		return nil, err
	}

	//"N:*" always matches at least the newest message, even if its UID < N
	if crit.MinUID > 0 {
		kept := uids[:0]
		for _, u := range uids {
			if u >= crit.MinUID {
				kept = append(kept, u)
			}
		}
		uids = kept
	}
	c.st = stateSelected
	return uids, nil
}

// Fetches 'From', 'Subject' and 'Date' header by UID without marking the messages as read.
func (c *Client) UIDFetchHeaders(uids []uint32) ([]FetchedMessage, error) {
	if err := c.requireState(stateSelected); err != nil {
		return nil, fmt.Errorf("imap: uid fetch: %w", err)
	}
	if len(uids) == 0 {
		return nil, nil
	}
	cmd := "UID FETCH " + uidSet(uids) + " (UID BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)])"
	resp, err := c.Execute(cmd)
	if err != nil {
		return nil, fmt.Errorf("imap: uid fetch: %w", err)
	}
	return parseFetchResponses(resp)
}

// Render UIDs as IMAP sequence
func uidSet(uids []uint32) string {
	parts := make([]string, len(uids))
	for i, u := range uids {
		parts[i] = strconv.FormatUint(uint64(u), 10)
	}
	return strings.Join(parts, ",")
}

// Formats s as IMAP quoted string
func quote(s string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
	return `"` + escaped + `"`
}

var ErrWrongState = errors.New("imap: command not valid in the current state")

func (c *Client) requireState(allowed ...state) error {
	if slices.Contains(allowed, c.st) {
		return nil
	}
	return fmt.Errorf("%w (state %d)", ErrWrongState, c.st)
}

var ErrResponseTooLarge = errors.New("imap: server response exceeds size limit")

func (b *budget) take(n int) error {
	if n < 0 || n > b.left {
		return ErrResponseTooLarge
	}
	b.left -= n
	return nil
}

func (c *Client) responseLimit() int {
	if c.maxResponse > 0 {
		return c.maxResponse
	}
	return defaultMaxResponse
}

func (c *Client) abort() {
	c.conn.Close()
	c.st = stateLogout
}
