package mail

import (
	"slices"
	"strings"
	"testing"
)

func TestHeadersGet(t *testing.T) {
	tests := []struct {
		name, raw, header, want string
	}{
		{"plain", "Subject: Hello\r\n\r\n", "Subject", "Hello"},
		{"name is case-insensitive", "subject: Hello\r\n\r\n", "SUBJECT", "Hello"},
		{"utf-8 base64", "Subject: =?UTF-8?B?Q29tdW5pY2HDp8Ojbw==?=\r\n\r\n", "Subject", "Comunicação"},
		{"utf-8 quoted-printable", "Subject: =?UTF-8?Q?Reuni=C3=A3o?=\r\n\r\n", "Subject", "Reunião"},
		{"iso-8859-1", "Subject: =?ISO-8859-1?Q?Reuni=E3o?=\r\n\r\n", "Subject", "Reunião"},
		{"charset from x/net", "Subject: =?windows-1252?Q?Caf=E9?=\r\n\r\n", "Subject", "Café"},
		{"unknown charset is left as received", "Subject: =?x-unknown?Q?abc?=\r\n\r\n", "Subject", "=?x-unknown?Q?abc?="},
		{"folded line", "Subject: first\r\n second\r\n\r\n", "Subject", "first second"},
		{"missing header", "From: a@example.com\r\n\r\n", "Subject", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := ParseHeaders([]byte(tt.raw))
			if err != nil {
				t.Fatal(err)
			}
			if got := h.Get(tt.header); got != tt.want {
				t.Errorf("Get(%q) = %q, want %q", tt.header, got, tt.want)
			}
		})
	}
}

func TestParseHeadersEdgeCases(t *testing.T) {
	if _, err := ParseHeaders([]byte("Subject: no blank line at the end")); err != nil {
		t.Errorf("a block without the final blank line should be accepted: %v", err)
	}
	if _, err := ParseHeaders([]byte("this line has no colon\r\n\r\n")); err == nil {
		t.Error("a malformed header line should be an error")
	}
	big := []byte("Subject: " + strings.Repeat("x", maxHeaderBytes) + "\r\n\r\n")
	if _, err := ParseHeaders(big); err == nil {
		t.Error("an oversized header block should be an error")
	}
}

func TestValuesKeepsMessageOrder(t *testing.T) {
	raw := "Authentication-Results: first\r\nSubject: x\r\nAuthentication-Results: second\r\n\r\n"
	h, err := ParseHeaders([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := h.Values("authentication-results"), []string{"first", "second"}; !slices.Equal(got, want) {
		t.Errorf("Values = %v, want %v", got, want)
	}
}

func TestSender(t *testing.T) {
	tests := []struct {
		name, from, wantName, wantAddr string
		wantErr                        bool
	}{
		{"name and address", "From: Freedcamp <do-not-reply@freedcamp.com>\r\n\r\n", "Freedcamp", "do-not-reply@freedcamp.com", false},
		{"address is lower-cased", "From: X@FREEDCAMP.COM\r\n\r\n", "", "x@freedcamp.com", false},
		{"encoded display name", "From: =?UTF-8?Q?Jo=C3=A3o?= <j@example.com>\r\n\r\n", "João", "j@example.com", false},
		{"several addresses", "From: a@example.com, b@example.com\r\n\r\n", "", "", true},
		{"missing", "Subject: x\r\n\r\n", "", "", true},
		{"garbage", "From: not an address\r\n\r\n", "", "", true},
		{"unquoted name that looks like an address is rejected",
			"From: a@evil.test <b@freedcamp.com>\r\n\r\n", "", "", true},
		{"quoted name that looks like an address is kept as the name",
			`From: "a@evil.test" <b@freedcamp.com>` + "\r\n\r\n", "a@evil.test", "b@freedcamp.com", false},	
  }
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := ParseHeaders([]byte(tt.from))
			if err != nil {
				t.Fatal(err)
			}
			name, addr, err := h.Sender()
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if name != tt.wantName || addr != tt.wantAddr {
				t.Errorf("Sender() = (%q, %q), want (%q, %q)", name, addr, tt.wantName, tt.wantAddr)
			}
		})
	}
}
