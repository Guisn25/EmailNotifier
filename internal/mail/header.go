package mail

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	netmail "net/mail"
	"net/textproto"
	"strings"

	"golang.org/x/net/html/charset"
)

const maxHeaderBytes = 1 << 20

type Headers struct {
	h netmail.Header
}

func ParseHeaders(raw []byte) (Headers, error) {
	if len(raw) > maxHeaderBytes {
		return Headers{}, fmt.Errorf("mail: header block is %d bytes, limit is %d", len(raw), maxHeaderBytes)
	}
	r := io.MultiReader(bytes.NewReader(raw), strings.NewReader("\r\n\r\n"))
	msg, err := netmail.ReadMessage(r)
	if err != nil {
		return Headers{}, fmt.Errorf("mail: parse header: %w", err)
	}
	return Headers{h: msg.Header}, nil
}

// Return the first value of the named header. RFC 2047 decoded
func (h Headers) Get(name string) string {
	return decodeWords(h.h.Get(name))
}

// Returns the raw values of every header with that name
func (h Headers) Values(name string) []string {
	return textproto.MIMEHeader(h.h).Values(name)
}

// Returns the display name and the address of the From header
func (h Headers) Sender() (name, addr string, err error) {
	a, err := netmail.ParseAddress(h.h.Get("From"))
	if err != nil {
		return "", "", fmt.Errorf("mail: bad From header: %w", err)
	}
	return a.Name, strings.ToLower(a.Address), nil
}

var wordDecoder = &mime.WordDecoder{CharsetReader: charset.NewReaderLabel}

func decodeWords(s string) string {
	if dec, err := wordDecoder.DecodeHeader(s); err == nil {
		return dec
	}
	return s
}
