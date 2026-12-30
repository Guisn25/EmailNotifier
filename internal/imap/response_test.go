package imap

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// Builds a []Untagged from plain lines
func untagged(lines ...string) []Untagged {
	out := make([]Untagged, len(lines))
	for i, l := range lines {
		out[i] = Untagged{Line: l}
	}
	return out
}

func TestParseTagged(t *testing.T) {
	tests := []struct {
		name, line, wantStatus, wantText string
		wantOK                           bool
	}{
		{"ok with text", "A0001 OK done", "OK", "done", true},
		{"ok without text", "A0001 OK", "OK", "", true},
		{"status is upper-cased", "A0001 no [AUTHENTICATIONFAILED] bad", "NO", "[AUTHENTICATIONFAILED] bad", true},
		{"other tag", "A0002 OK x", "", "", false},
		{"tag is only a prefix", "A00011 OK x", "", "", false},
		{"untagged line", "* OK x", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, text, ok := parseTagged(tt.line, "A0001")
			if status != tt.wantStatus || text != tt.wantText || ok != tt.wantOK {
				t.Errorf("parseTagged(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.line, status, text, ok, tt.wantStatus, tt.wantText, tt.wantOK)
			}
		})
	}
}

func TestParseSearch(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		want    []uint32
		wantErr bool
	}{
		{"several results", []string{"* SEARCH 4 9 12"}, []uint32{4, 9, 12}, false},
		{"no results", []string{"* SEARCH"}, nil, false},
		{"unrelated lines ignored", []string{"* 3 EXISTS", "* SEARCH 7"}, []uint32{7}, false},
		{"several SEARCH lines", []string{"* SEARCH 1 2", "* SEARCH 3"}, []uint32{1, 2, 3}, false},
		{"not a number", []string{"* SEARCH 4 x"}, nil, true},
		{"negative number", []string{"* SEARCH -1"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseSearch(&Response{Untagged: untagged(tt.lines...)})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseMailbox(t *testing.T) {
	tests := []struct {
		name    string
		resp    *Response
		want    Mailbox
		wantErr bool
	}{
		{
			name: "typical gmail response",
			resp: &Response{
				Untagged: untagged(
					`* FLAGS (\Answered \Seen)`,
					`* OK [PERMANENTFLAGS ()] Flags permitted.`,
					`* OK [UIDVALIDITY 7] UIDs valid.`,
					`* 1234 EXISTS`,
					`* 0 RECENT`,
					`* OK [UIDNEXT 5678] Predicted next UID.`,
				),
				Text: "[READ-ONLY] INBOX selected. (Success)",
			},
			want: Mailbox{Name: "INBOX", Exists: 1234, UIDValidity: 7, UIDNext: 5678, ReadOnly: true},
		},
		{
			name: "keywords are case-insensitive",
			resp: &Response{Untagged: untagged("* 3 exists", "* OK [uidvalidity 9] x")},
			want: Mailbox{Name: "INBOX", Exists: 3, UIDValidity: 9},
		},
		{
			name: "unknown lines are ignored",
			resp: &Response{Untagged: untagged("* WHATEVER 1 2 3", "*", "", "* OK [UIDVALIDITY 3] ok")},
			want: Mailbox{Name: "INBOX", UIDValidity: 3},
		},
		{
			name:    "EXISTS is not a number",
			resp:    &Response{Untagged: untagged("* abc EXISTS", "* OK [UIDVALIDITY 7] x")},
			wantErr: true,
		},
		{
			name:    "EXISTS overflows uint32",
			resp:    &Response{Untagged: untagged("* 99999999999 EXISTS", "* OK [UIDVALIDITY 7] x")},
			wantErr: true,
		},
		{
			name:    "UIDNEXT is negative",
			resp:    &Response{Untagged: untagged("* OK [UIDVALIDITY 7] x", "* OK [UIDNEXT -1] x")},
			wantErr: true,
		},
		{
			name:    "UIDVALIDITY is zero",
			resp:    &Response{Untagged: untagged("* OK [UIDVALIDITY 0] x")},
			wantErr: true,
		},
		{
			name:    "UIDVALIDITY missing",
			resp:    &Response{Untagged: untagged("* 5 EXISTS")},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMailbox("INBOX", tt.resp)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %+v", *got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if *got != tt.want {
				t.Errorf("got %+v, want %+v", *got, tt.want)
			}
		})
	}
}

func TestParseFetchResponses(t *testing.T) {
	hdr := "From: a@example.com\r\nSubject: hi\r\n\r\n"
	marker := fmt.Sprintf("{%d}", len(hdr))
	section := "BODY[HEADER.FIELDS (FROM SUBJECT DATE)]"
	withHdr := func(line string) Untagged { // a line that carries hdr as its only literal
		return Untagged{Line: line, Literals: [][]byte{[]byte(hdr)}}
	}

	tests := []struct {
		name    string
		in      []Untagged
		want    []FetchedMessage
		wantErr bool
	}{
		{
			name: "uid then header",
			in:   []Untagged{withHdr("* 7 FETCH (UID 99 " + section + " " + marker + ")")},
			want: []FetchedMessage{{SeqNum: 7, UID: 99, Header: []byte(hdr)}},
		},
		{
			name: "header then uid",
			in:   []Untagged{withHdr("* 7 FETCH (" + section + " " + marker + " UID 99)")},
			want: []FetchedMessage{{SeqNum: 7, UID: 99, Header: []byte(hdr)}},
		},
		{
			name: "other attributes are skipped",
			in:   untagged(`* 7 FETCH (FLAGS (\Seen \Flagged) INTERNALDATE "01-Jan-2026 10:00:00 +0000" RFC822.SIZE 1234 UID 99)`),
			want: []FetchedMessage{{SeqNum: 7, UID: 99}},
		},
		{
			name: "NIL header",
			in:   untagged("* 7 FETCH (UID 99 " + section + " NIL)"),
			want: []FetchedMessage{{SeqNum: 7, UID: 99}},
		},
		{
			name: "two messages",
			in: []Untagged{
				withHdr("* 1 FETCH (UID 10 " + section + " " + marker + ")"),
				withHdr("* 2 FETCH (UID 11 " + section + " " + marker + ")"),
			},
			want: []FetchedMessage{
				{SeqNum: 1, UID: 10, Header: []byte(hdr)},
				{SeqNum: 2, UID: 11, Header: []byte(hdr)},
			},
		},
		{
			name: "unsolicited flags update is ignored",
			in:   untagged(`* 5 FETCH (FLAGS (\Seen))`, "* 3 EXISTS", "* SEARCH 1"),
			want: nil,
		},
    {
      name: "full body with partial-fetch origin",
      in:   []Untagged{{Line: "* 7 FETCH (UID 99 BODY[]<0> " + marker + ")", Literals: [][]byte{[]byte(hdr)}}},
      want: []FetchedMessage{{SeqNum: 7, UID: 99, Body: []byte(hdr)}},
    },
		{name: "literal marker without data", in: untagged("* 7 FETCH (UID 99 " + section + " {5})"), wantErr: true},
		{name: "literal length mismatch",
			in:      []Untagged{{Line: "* 7 FETCH (UID 99 " + section + " {5})", Literals: [][]byte{[]byte("abc")}}},
			wantErr: true},
		{name: "bad sequence number", in: untagged("* x FETCH (UID 1)"), wantErr: true},
		{name: "UID is not a number", in: untagged("* 7 FETCH (UID abc)"), wantErr: true},
		{name: "missing closing parenthesis", in: untagged(`* 7 FETCH (UID 5 FLAGS (\Seen)`), wantErr: true},
		{name: "unterminated quoted string", in: untagged(`* 7 FETCH (UID 5 INTERNALDATE "abc)`), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseFetchResponses(&Response{Untagged: tt.in})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
