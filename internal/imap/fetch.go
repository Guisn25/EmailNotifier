package imap

import (
	"errors"
	"fmt"
	"strings"
)

// Holds the attributes the server returned ofr one message
type FetchedMessage struct {
	SeqNum uint32
	UID    uint32
	Header []byte
}

// Extracts FETCH data from the untagged responses. Ignores lines without a UID
func parseFetchResponses(resp *Response) ([]FetchedMessage, error) {
	var msgs []FetchedMessage
	for _, u := range resp.Untagged {
		fields := strings.SplitN(strings.TrimPrefix(u.Line, "* "), " ", 3)
		if len(fields) < 3 || !strings.EqualFold(fields[1], "FETCH") {
			continue
		}
		seq, err := parseUint32(fields[0])
		if err != nil {
			return nil, fmt.Errorf("imap: bad FETCH seqeunce number %q: %w", fields[0], err)
		}
		msg, err := parseFetchItems(fields[2], u.Literals)
		if err != nil {
			return nil, fmt.Errorf("imap: bad FETCH response for message %d: %w", seq, err)
		}
		if msg.UID == 0 {
			continue
		}
		msg.SeqNum = seq
		msgs = append(msgs, *msg)
	}
	return msgs, nil
}

// Parses "*UID 99 BODY[...] {n} ...)"
func parseFetchItems(s string, lits [][]byte) (*FetchedMessage, error) {
	l := &lexer{s: s, lits: lits}

	open, err := l.next()
	if err != nil {
		return nil, err
	}
	if open.kind != tokLParen {
		return nil, errors.New("Expected '(' after FETCH")
	}

	msg := &FetchedMessage{}
	for {
		name, err := l.next()
		if err != nil {
			return nil, err
		}
		if name.kind == tokRParen {
			return msg, nil
		}
		if name.kind != tokAtom {
			return nil, errors.New("expected an attribute name")
		}
		switch key := strings.ToUpper(name.text); {
		case key == "UID":
			v, err := l.next()
			if err != nil {
				return nil, err
			}
			if v.kind != tokAtom {
				return nil, errors.New("UID value is not a number")
			}
			n, err := parseUint32(v.text)
			if err != nil {
				return nil, fmt.Errorf("bad UID: %w", err)
			}
			msg.UID = n

		case strings.HasPrefix(key, "BODY[HEADER"):
			v, err := l.next()
			if err != nil {
				return nil, err
			}
			switch {
			case v.kind == tokLiteral:
				msg.Header = v.data
			case v.kind == tokString:
				msg.Header = []byte(v.text)
			case v.kind == tokAtom && strings.EqualFold(v.text, "NIL"):
				//No such section
			default:
				return nil, errors.New("unexpected value for header section")
			}
		default:
			if err := l.skipValue(); err != nil {
				return nil, err
			}
		}
	}
}
