package imap

import( 
  "testing"
  "slices"
)

func TestParseTagged(t *testing.T){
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
		name     string
		untagged []string
		want     []uint32
		wantErr  bool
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
			got, err := parseSearch(&Response{Untagged: tt.untagged})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseMailbox(t *testing.T){
  tests := []struct{
    name    string
    resp   *Response
    want    Mailbox
    wantErr bool
  }{
    {
			name: "typical gmail response",
			resp: &Response{
				Untagged: []string{
					`* FLAGS (\Answered \Seen)`,
					`* OK [PERMANENTFLAGS ()] Flags permitted.`,
					`* OK [UIDVALIDITY 7] UIDs valid.`,
					`* 1234 EXISTS`,
					`* 0 RECENT`,
					`* OK [UIDNEXT 5678] Predicted next UID.`,
				},
				Text: "[READ-ONLY] INBOX selected. (Success)",
			},
			want: Mailbox{Name: "INBOX", Exists: 1234, UIDValidity: 7, UIDNext: 5678, ReadOnly: true},
		},
		{
			name: "keywords are case-insensitive",
			resp: &Response{Untagged: []string{"* 3 exists", "* OK [uidvalidity 9] x"}},
			want: Mailbox{Name: "INBOX", Exists: 3, UIDValidity: 9},
		},
		{
			name: "unknown lines are ignored",
			resp: &Response{Untagged: []string{"* WHATEVER 1 2 3", "*", "", "* OK [UIDVALIDITY 3] ok"}},
			want: Mailbox{Name: "INBOX", UIDValidity: 3},
		},
		{
			name:    "EXISTS is not a number",
			resp:    &Response{Untagged: []string{"* abc EXISTS", "* OK [UIDVALIDITY 7] x"}},
			wantErr: true,
		},
		{
			name:    "EXISTS overflows uint32",
			resp:    &Response{Untagged: []string{"* 99999999999 EXISTS", "* OK [UIDVALIDITY 7] x"}},
			wantErr: true,
		},
		{
			name:    "UIDNEXT is negative",
			resp:    &Response{Untagged: []string{"* OK [UIDVALIDITY 7] x", "* OK [UIDNEXT -1] x"}},
			wantErr: true,
		},
		{
			name:    "UIDVALIDITY is zero",
			resp:    &Response{Untagged: []string{"* OK [UIDVALIDITY 0] x"}},
			wantErr: true,
		},
		{
			name:    "UIDVALIDITY missing",
			resp:    &Response{Untagged: []string{"* 5 EXISTS"}},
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
