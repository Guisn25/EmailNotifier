package imap

import (
	"errors"
	"fmt"
	"strings"
)

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokAtom
	tokString
	tokLiteral
	tokLParen
	tokRParen
)

type token struct {
	kind tokenKind
	text string
	data []byte
}

type lexer struct {
	s    string
	pos  int
	lits [][]byte
}

func (l *lexer) next() (token, error) {
	for l.pos < len(l.s) && l.s[l.pos] == ' ' {
		l.pos++
	}
	if l.pos >= len(l.s) {
		return token{kind: tokEOF}, nil
	}
	switch l.s[l.pos] {
	case '(':
		l.pos++
		return token{kind: tokLParen}, nil
	case ')':
		l.pos++
		return token{kind: tokRParen}, nil
	case '"':
		return l.quoted()
	case '{':
		return l.literal()
	default:
		return l.atom(), nil
	}
}

func (l *lexer) quoted() (token, error) {
	var b strings.Builder
	for i := l.pos + 1; i < len(l.s); i++ {
		switch c := l.s[i]; c {
		case '\\':
			i++
			if i >= len(l.s) {
				return token{}, errors.New("imap: truncated escape in quoted string")
			}
			b.WriteByte(l.s[i])
		case '"':
			l.pos = i + 1
			return token{kind: tokString, text: b.String()}, nil
		default:
			b.WriteByte(c)
		}
	}
	return token{}, errors.New("imap: unterminated quoted string")
}

func (l *lexer) literal() (token, error) {
	end := strings.IndexByte(l.s[l.pos:], '}')
	if end < 0 {
		return token{}, errors.New("imap: unterminated literal marker")
	}
	n, err := parseUint32(l.s[l.pos+1 : l.pos+end])
	if err != nil {
		return token{}, fmt.Errorf("imap: bad literal marker: %w", err)
	}
	if len(l.lits) == 0 || uint64(len(l.lits[0])) != uint64(n) {
		return token{}, errors.New("imap: literal marker does not match the data received")
	}
	data := l.lits[0]
	l.lits = l.lits[1:]
	l.pos += end + 1
	return token{kind: tokLiteral, data: data}, nil
}

// Read unquoted word
func (l *lexer) atom() token {
	start := l.pos
	for l.pos < len(l.s) {
		c := l.s[l.pos]
		if c == ' ' || c == '(' || c == ')' {
			break
		}
		if c == '[' {
			end := strings.IndexByte(l.s[l.pos:], ']')
			if end < 0 {
				l.pos = len(l.s)
				break
			}
			l.pos += end
		}
		l.pos++
	}
	return token{kind: tokAtom, text: l.s[start:l.pos]}
}

// Consumes one value
func (l *lexer) skipValue() error {
	tok, err := l.next()
	if err != nil {
		return err
	}
	switch tok.kind {
	case tokEOF, tokRParen:
		return errors.New("imap: expected a value")
	case tokLParen:
		for depth := 1; depth > 0; {
			t, err := l.next()
			if err != nil {
				return err
			}
			switch t.kind {
			case tokEOF:
				return errors.New("imap: unterminated list")
			case tokLParen:
				depth++
			case tokRParen:
				depth--
			}
		}
	}
	return nil

}
