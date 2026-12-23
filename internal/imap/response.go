package imap

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Describes the state of a mailbox after EXAMINE/SELECT
type Mailbox struct {
	Name        string
	Exists      uint32
	UIDValidity uint32
	UIDNext     uint32
	ReadOnly    bool
}

// Result of a command that completed with OK
type Response struct {
	Untagged []string //untagged lines ("* ...")
	Text     string   //text after "OK" on tagged line
}

// Builds a Mailbox from the response to EXAMINE/SELECT
func parseMailbox(name string, resp *Response) (*Mailbox, error) {
	mb := &Mailbox{
		Name:     name,
		ReadOnly: strings.HasPrefix(resp.Text, "[READ-ONLY]"),
	}

	for _, line := range resp.Untagged {
		body := strings.TrimPrefix(line, "* ")
		fields := strings.Fields(body)

		switch {
		case len(fields) == 2 && strings.EqualFold(fields[1], "EXISTS"):
			n, err := parseUint32(fields[0])
			if err != nil {
				return nil, fmt.Errorf("imap: bad EXISTS line %q: %w", line, err)
			}
			mb.Exists = n
		case strings.HasPrefix(body, "OK ["):
			inside, _, ok := strings.Cut(body[len("OK ["):], "]")
			if !ok {
				continue
			}
			code, arg, _ := strings.Cut(inside, " ")
			switch strings.ToUpper(code) {
			case "UIDVALIDITY":
				n, err := parseUint32(arg)
				if err != nil {
					return nil, fmt.Errorf("imap: bad UIDVALIDITY in %q: %w", line, err)
				}
				mb.UIDValidity = n
			case "UIDNEXT":
				n, err := parseUint32(arg)
				if err != nil {
					return nil, fmt.Errorf("imap: bad UIDNEXT in %q: %w", line, err)
				}
				mb.UIDNext = n
			}
		}
	}

	if mb.UIDValidity == 0 {
		return nil, errors.New("imap: server did not report UIDVALIDITY")
	}
	return mb, nil
}

// Checks the tags, if it completes returns status and text
func parseTagged(line, tag string) (status, text string, ok bool) {
	rest, found := strings.CutPrefix(line, tag+" ")
	if !found {
		return "", "", false
	}
	status, text, _ = strings.Cut(rest, " ")
	return strings.ToUpper(status), text, true
}

// Parses a decimal number that must fit in 32 bits.
func parseUint32(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, err
	}
	return uint32(n), nil
}
