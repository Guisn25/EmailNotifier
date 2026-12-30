package mail

import (
	"fmt"
	"strings"
	"testing"
)

// crlf lets the messages below be written with plain newlines.
func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func TestParseMessage(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantText string
		wantHTML string
	}{
		{"single html part, 8bit utf-8", crlf(`Content-Type: text/html; charset=UTF-8
Content-Transfer-Encoding: 8bit

<p>Olá, ação</p>`), "", "<p>Olá, ação</p>"},

		{"no Content-Type means plain text", crlf(`Subject: x

hello`), "hello", ""},

		{"quoted-printable in latin-1", crlf(`Content-Type: text/plain; charset=ISO-8859-1
Content-Transfer-Encoding: quoted-printable

Reuni=E3o`), "Reunião", ""},

		{"base64 with line breaks", crlf(`Content-Type: text/plain; charset=UTF-8
Content-Transfer-Encoding: base64

Q29tdW5p
Y2HDp8Ojbw==`), "Comunicação", ""},

		{"invalid utf-8 is replaced", "Content-Type: text/plain; charset=UTF-8\r\n\r\nok\xffend", "ok\uFFFDend", ""},

		{"multipart/alternative", crlf(`Content-Type: multipart/alternative; boundary=X

--X
Content-Type: text/plain; charset=UTF-8

plain part
--X
Content-Type: text/html; charset=UTF-8
Content-Transfer-Encoding: quoted-printable

<b>caf=C3=A9</b>
--X--
`), "plain part", "<b>café</b>"},

		{"nested multipart with an attachment", crlf(`Content-Type: multipart/mixed; boundary=M

--M
Content-Type: multipart/alternative; boundary=A

--A
Content-Type: text/plain

plain
--A
Content-Type: text/html

<i>html</i>
--A--
--M
Content-Type: application/pdf
Content-Transfer-Encoding: base64
Content-Disposition: attachment; filename=x.pdf

JVBERi0=
--M--
`), "plain", "<i>html</i>"},

		{"text attachment is ignored", crlf(`Content-Type: multipart/mixed; boundary=M

--M
Content-Type: text/plain
Content-Disposition: attachment; filename=notes.txt

attached notes
--M
Content-Type: text/plain

inline text
--M--
`), "inline text", ""},

		{"unsupported transfer encoding skips only that part", crlf(`Content-Type: multipart/alternative; boundary=A

--A
Content-Type: text/plain
Content-Transfer-Encoding: x-uuencode

begin 644 x
--A
Content-Type: text/html

<p>ok</p>
--A--
`), "", "<p>ok</p>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := ParseMessage([]byte(tt.raw))
			if err != nil {
				t.Fatal(err)
			}
			if m.Text != tt.wantText || m.HTML != tt.wantHTML {
				t.Errorf("got text %q and html %q, want %q and %q", m.Text, m.HTML, tt.wantText, tt.wantHTML)
			}
		})
	}
}

func TestParseMessageKeepsFullHeaders(t *testing.T) {
	m, err := ParseMessage([]byte(crlf("Subject: Hello\nFrom: a@example.com\nContent-Type: text/plain\n\nbody")))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Headers.Get("Subject"); got != "Hello" {
		t.Errorf("Subject = %q", got)
	}
}

func TestParseMessageRejectsHostileStructure(t *testing.T) {
	var many strings.Builder
	many.WriteString("Content-Type: multipart/mixed; boundary=M\r\n\r\n")
	for i := 0; i < maxParts+1; i++ {
		many.WriteString("--M\r\nContent-Type: text/plain\r\n\r\nx\r\n")
	}
	many.WriteString("--M--\r\n")

	var deep strings.Builder
	deep.WriteString("Content-Type: multipart/mixed; boundary=b0\r\n\r\n")
	for i := 0; i <= maxDepth+1; i++ {
		fmt.Fprintf(&deep, "--b%d\r\nContent-Type: multipart/mixed; boundary=b%d\r\n\r\n", i, i+1)
	}

	tests := []struct{ name, raw string }{
		{"multipart without a boundary", "Content-Type: multipart/mixed\r\n\r\n--M\r\n\r\nx"},
		{"too many parts", many.String()},
		{"nesting too deep", deep.String()},
		{"text part over the limit", "Content-Type: text/plain\r\n\r\n" + strings.Repeat("a", maxTextBytes+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseMessage([]byte(tt.raw)); err == nil {
				t.Error("expected an error")
			}
		})
	}
}
