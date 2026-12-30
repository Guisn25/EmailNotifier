package mail

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"

	"golang.org/x/net/html/charset"
)

const(
  maxMessageBytes = 8 << 20
  maxTextBytes    = 4 << 20
  maxParts        = 100
  maxDepth        = 5
)

type Message struct{
  Headers Headers
  Text    string
  HTML    string
}

//Parses a complete raw message.
func ParseMessage(raw []byte) (*Message, error) {
  if len(raw) > maxMessageBytes {
    return nil, fmt.Errorf("mail: message is %d bytes, limit is %d", len(raw), maxMessageBytes)
  }
  nm, err := netmail.ReadMessage(bytes.NewReader(raw))
  if err != nil {
    return nil, fmt.Errorf("mail: parse message: %w", err)
  }
  m := &Message{Headers: Headers{h: nm.Header}}
  w := &walker{msg: m}
  if err := w.entity(textproto.MIMEHeader(nm.Header), nm.Body, 0); err != nil {
    return nil, err
  }
  return m, nil
}

type walker struct {
  msg    *Message
  parts   int
}

func (w *walker) entity(h textproto.MIMEHeader, body io.Reader, depth int) error {
  if depth > maxDepth {
    return errors.New("mail: MIME nesting too deep")
 }
  w.parts++
  if w.parts > maxParts {
    return errors.New("mail: too many MIME parts")
  }

  ctype := h.Get("Content-Type")
  if ctype == "" {
    ctype = "text/plain; charset=us-ascii"
  }
  mediaType, params, err := mime.ParseMediaType(ctype)
  if err != nil {
    ctype, mediaType, params = "text/plain", "text/plain", nil
  }

  if strings.HasPrefix(mediaType, "multipart/") {
    boundary := params["boundary"]
    if boundary == "" {
      return errors.New("mail: multipart entity without a boundary")
    }
    mr := multipart.NewReader(body, boundary)
    for{
      part, err := mr.NextRawPart()
      if err == io.EOF {
        return nil
      }
      if err != nil {
        return fmt.Errorf("mail: multipart: %w", err)
      }
      if err := w.entity(part.Header, part, depth+1); err != nil {
        return err
      }
    }
  }
  return w.leaf(h, body, mediaType, ctype)
}

//Decods tex/plain or text/html and stores the first of each kind
func (w *walker) leaf(h textproto.MIMEHeader, body io.Reader, mediaType, ctype string) error {
  isHTML := mediaType == "text/html"
  if !isHTML && mediaType != "text/plain" {
    return nil
  }
  if disp, _, _ := mime.ParseMediaType(h.Get("Content-Disposition")); disp == "attachment" {
    return nil
  }
  if (isHTML && w.msg.HTML != "") || (!isHTML && w.msg.Text != "") {
    return nil
  }

  raw, ok := decodeTransfer(h.Get("Content-Transfer-Encoding"), body)
  if !ok {
    return nil
  }
  text, err := charset.NewReader(raw, ctype)
  if err != nil {
    return fmt.Errorf("mail: charset: %w", err)
  }
  data, err := io.ReadAll(io.LimitReader(text, maxTextBytes+1))
  if err != nil {
    return fmt.Errorf("mail: reading %s part: %w", mediaType, err)
  }
  if len(data) > maxTextBytes {
    return fmt.Errorf("mail: %s part larger than %d bytes", mediaType, maxTextBytes)
  }
  s := strings.ToValidUTF8(string(data), "\uFFFD")
  if isHTML {
    w.msg.HTML = s
  } else {
    w.msg.Text = s
  }
  return nil
}

func decodeTransfer(encoding string, r io.Reader) (decode io.Reader, ok bool) {
  switch strings.ToLower(strings.TrimSpace(encoding)) {
  case "", "7bit", "8bit", "binary":
    return r, true
  case "quoted-printable":
    return quotedprintable.NewReader(r), true
  case "base64":
    return base64.NewDecoder(base64.StdEncoding, r), true
  }
  return nil, false
}
