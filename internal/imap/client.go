package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type state int

const (
	stateNotAuthenticated state = iota
	stateAuthenticated
	stateSelected
	stateLogout
)
const defaultCommandTimeout = 30 * time.Second
const defaultMaxResponse = 64 << 20 //64 MiB
// budget for a line waiting with no commands
const unsolicitedLimit = 1 << 20

const eventBuffer = 16

const headerFields = "FROM SUBJECT DATE AUTHENTICATION-RESULTS X-MAILER"

var stateNames = [...]string{"NotAuthenticated", "Authenticated", "Selected", "Logout"}

func (st state) String() string {
	if st < 0 || int(st) >= len(stateNames) {
		return fmt.Sprintf("Status(%d)", int(st))
	}
	return stateNames[st]
}

func (k EventKind) String() string {
	switch k {
	case EventExists:
		return "EXISTS"
	case EventExpunge:
		return "EXPUNGE"
	case EventBye:
		return "BYE"
	default:
		return "UNKNOWN"
	}
}

// Speaks IMAP over Conn
type Client struct {
	conn        *Conn
	tags        tagGen
	st          state //owned by the goroutine, untouchable by reader
	maxResponse int

	events chan Event //written only by the reade goroutine

	cmdMu sync.Mutex

	mu  sync.Mutex //protects cur and err
	cur *inflight  //command in wait
	err error      //why the goroutine died

	cmdTimeout time.Duration
}

// Starts the reader goroutine for an already-connected conn
func newClient(conn *Conn) *Client {
	c := &Client{conn: conn, events: make(chan Event, eventBuffer)}
	go c.readLoop()
	return c
}

// Returns the channel of unoslicited erver notifications
func (c *Client) Events() <-chan Event {
	return c.events
}

// Hands sv to the consumer without ever blocking the reader
func (c *Client) publish(ev Event) {
	select {
	case c.events <- ev:
	default:
	}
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

// Handback from reader's goroutine's Execute call waiting for a command
type result struct {
	resp *Response
	err  error
}

// Command currently in wait for response
type inflight struct {
	tag    string
	resp   *Response
	budget *budget
	reply  chan result //capacity 1
	cont   chan struct{}
}

// Noop asks the server to report any pending changes.
func (c *Client) Noop() error {
	if err := c.requireState(stateNotAuthenticated, stateAuthenticated, stateSelected); err != nil {
		return fmt.Errorf("imap: noop: %w", err)
	}
	_, err := c.Execute("NOOP")
	return err
}

// Connects to addr, reads greeting and returns Client
func Dial(ctx context.Context, addr string) (*Client, error) {
	conn, err := dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	conn.SetReadTimeout(dialTimeout)
	greeting, err := conn.ReadLine()
	conn.SetReadTimeout(0)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !strings.HasPrefix(greeting, "* OK") {
		conn.Close()
		return nil, err
	}
	return newClient(conn), nil
}

// Closes connection without goodbye
func (c *Client) Close() error {
	return c.conn.Close()
}

// Sends command and read line until tagged completion
func (c *Client) Execute(command string) (*Response, error) {
	if strings.ContainsAny(command, "\r\n") {
		return nil, errors.New("imap: command contains CR or LF")
	}
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	cmd, err := c.begin(command, false)
	if err != nil {
		return nil, err
	}
	return c.settle(<-cmd.reply)
}

// Puts session in IDLE and blocks until ctx is done. A clean exit can be checked by ctx.Err()
func (c *Client) Idle(ctx context.Context) error {
	if err := c.requireState(stateSelected); err != nil {
		return fmt.Errorf("imap: idle: %w", err)
	}
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	cmd, err := c.begin("IDLE", true)
	if err != nil {
		return fmt.Errorf("imap: idle: %w", err)
	}
	//Wait for "+ idling", for the server to refuse or the connection to fail
	select {
	case <-cmd.cont:
	case res := <-cmd.reply:
		return c.IdleResult(res)
	}
	//Idle until it's cancelled or the command ends itself
	select {
	case <-ctx.Done():
	case res := <-cmd.reply:
		return c.IdleResult(res)
	}
	//Leave Idle
	c.mu.Lock()
	if c.cur == cmd {
		c.armLocked()
	}
	c.mu.Unlock()
	if err := c.conn.WriteLine("DONE"); err != nil {
		c.fail(err)
	}
	return c.IdleResult(<-cmd.reply)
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
	c.conn.Close()
	if err != nil {
		return fmt.Errorf("imap: logout: %w", err)
	}
	return nil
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

// Register a command as the on in flight and sends it
func (c *Client) begin(command string, idle bool) (*inflight, error) {
	cmd := &inflight{
		tag:    c.tags.Next(),
		resp:   &Response{},
		budget: &budget{left: c.responseLimit()},
		reply:  make(chan result, 1),
	}
	if idle {
		cmd.cont = make(chan struct{}, 1)
	}

	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		c.st = stateLogout
		return nil, err
	}
	c.cur = cmd
	c.armLocked()
	c.mu.Unlock()

	if err := c.conn.WriteLine(cmd.tag + " " + command); err != nil {
		c.fail(err)
	}
	return cmd, nil
}

// Converts a command's result into return values, ending the session
func (c *Client) settle(res result) (*Response, error) {
	var ce *CommandError
	if res.err != nil && !errors.As(res.err, &ce) {
		c.st = stateLogout
	}
	return res.resp, res.err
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
	cmd := "UID FETCH " + uidSet(uids) + " (UID BODY.PEEK[HEADER.FIELDS (" + headerFields + ")])"
	resp, err := c.Execute(cmd)
	if err != nil {
		return nil, fmt.Errorf("imap: uid fetch: %w", err)
	}
	return parseFetchResponses(resp)
}

func (c *Client) IdleResult(res result) error {
	if _, err := c.settle(res); err != nil {
		return fmt.Errorf("imap: idle: %w", err)
	}
	return nil
}

var (
  ErrMessageTooLarge = errors.New("imap: message exxceeds the size limit")
  ErrNoSuchMessage   = errors.New("imap: no such message")
)

//Downloads the complete message without marking it as read from the UID
func (c *Client) UIDFetchMessage(uid uint32, maxSize int) ([]byte, error) {
  if err := c.requireState(stateSelected); err != nil {
    return  nil, fmt.Errorf("imap: uid fetch: %w", err)
  }
  if maxSize <= 0 || maxSize+1 > maxLiteralLen {
    return nil, fmt.Errorf("imap: uid fetch: invalid size limit %d", maxSize)
  }
  cmd := fmt.Sprintf("UID FETCH %d (UID BODY.PEEK[]<0.%d>)", uid, maxSize+1)
  resp, err := c.Execute(cmd)
  if err != nil {
    return nil, fmt.Errorf("imap: uid fetch: %w", err)
  }
  msgs, err := parseFetchResponses(resp)
  if err != nil {
    return nil, err
  }
  for _, m := range msgs {
    if m.UID != uid || m.Body == nil {
      continue
    }
    if len(m.Body) > maxSize {
      return nil, ErrMessageTooLarge
    }
    return m.Body, nil
  }
  return nil, ErrNoSuchMessage
}

func (c *Client) readLoop() {
	defer close(c.events)
	for {
		own := &budget{left: unsolicitedLimit}
		line, lits, err := c.conn.ReadLogicalLine(func(n int) error {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.cur != nil {
				return c.cur.budget.take(n)
			}
			return own.take(n)
		})
		if err == nil {
			err = c.dispatch(line, lits)
		}
		if err != nil {
			c.fail(err)
			return
		}
	}
}

// Routes one logical line from the server
func (c *Client) dispatch(line string, lits [][]byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.HasPrefix(line, "* ") {
		if ev, ok := parseEvent(line); ok {
			c.publish(ev)
		}
		if c.cur != nil && c.cur.cont == nil {
			c.cur.resp.Untagged = append(c.cur.resp.Untagged, Untagged{Line: line, Literals: lits})
		}
		return nil
	}
	if line == "+" || strings.HasPrefix(line, "+ ") {
		if c.cur == nil || c.cur.cont == nil {
			return fmt.Errorf("imap: unexpected continuation request from server: %q", line)
		}
		c.disarmLocked()
		select {
		case c.cur.cont <- struct{}{}:
		default:
		}
		return nil
	}
	if c.cur == nil {
		return fmt.Errorf("imap: unexpected line from server: %q", line)
	}
	status, text, ok := parseTagged(line, c.cur.tag)
	if !ok {
		return fmt.Errorf("imap: unexpected line from server: %q", line)
	}
	c.disarmLocked()
	if status == "OK" {
		c.cur.resp.Text = text
		c.cur.reply <- result{resp: c.cur.resp}
	} else {
		c.cur.reply <- result{err: &CommandError{Status: status, Text: text}}
	}
	c.cur = nil
	return nil
}

// Wakes waiting commands, closes connects and records why it's unusable
func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	c.err = err
	if c.cur != nil {
		c.cur.reply <- result{err: err}
		c.cur = nil
	}
	c.conn.Close()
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

func (c *Client) commandTimeout() time.Duration {
	if c.cmdTimeout > 0 {
		return c.cmdTimeout
	}
	return defaultCommandTimeout
}

func (c *Client) armLocked()    { c.conn.SetReadTimeout(c.commandTimeout()) }
func (c *Client) disarmLocked() { c.conn.SetReadTimeout(0) }
