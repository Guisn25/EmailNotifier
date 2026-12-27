package filter

import (
	"errors"
	"testing"
)

type fakeHeaders struct {
	addr string
	ar   []string
}

func (f fakeHeaders) Sender() (string, string, error) {
	if f.addr == "" {
		return "", "", errors.New("no sender")
	}
	return "", f.addr, nil
}

func (f fakeHeaders) Values(name string) []string { return f.ar }

const realisticAR = "mx.google.com; " +
	"dkim=pass header.i=@freedcamp.com header.s=sel1 header.b=abc123; " +
	"dkim=pass header.i=@amazonses.com header.s=sel2 header.b=def456; " +
	"spf=pass (google.com: domain of bounce@mailer.freedcamp.com designates 192.0.2.1 as permitted sender) " +
	"smtp.mailfrom=bounce@mailer.freedcamp.com"

func TestSentBy(t *testing.T) {
	tests := []struct {
		name string
		h    fakeHeaders
		want bool
	}{
		{"genuine", fakeHeaders{"do-not-reply@freedcamp.com", []string{realisticAR}}, true},
		{"header.d instead of header.i", fakeHeaders{"a@freedcamp.com", []string{"mx.google.com; dkim=pass header.d=freedcamp.com"}}, true},
		{"spoofed From, no authentication", fakeHeaders{"do-not-reply@freedcamp.com", nil}, false},
		{"From is another domain", fakeHeaders{"x@evil.test", []string{realisticAR}}, false},
		{"unknown authserv-id", fakeHeaders{"a@freedcamp.com", []string{"mx.evil.test; dkim=pass header.i=@freedcamp.com"}}, false},
		{"dkim failed", fakeHeaders{"a@freedcamp.com", []string{"mx.google.com; dkim=fail header.i=@freedcamp.com"}}, false},
		{"only another domain passed", fakeHeaders{"a@freedcamp.com", []string{"mx.google.com; dkim=pass header.i=@amazonses.com"}}, false},
		{"lookalike suffix", fakeHeaders{"a@freedcamp.com", []string{"mx.google.com; dkim=pass header.i=@evilfreedcamp.com"}}, false},
		{"lookalike prefix", fakeHeaders{"a@freedcamp.com", []string{"mx.google.com; dkim=pass header.i=@freedcamp.com.evil.test"}}, false},
		{"forged header below the real one", fakeHeaders{"a@freedcamp.com", []string{
			"mx.google.com; dkim=fail header.i=@freedcamp.com",
			"mx.google.com; dkim=pass header.i=@freedcamp.com",
		}}, false},
		{"fake pass smuggled into a comment", fakeHeaders{"a@freedcamp.com", []string{
			`mx.google.com; spf=pass (google.com: domain of "x; dkim=pass header.i=@freedcamp.com foo"@evil.test designates 192.0.2.1) smtp.mailfrom=evil.test`,
		}}, false},
		{"unterminated comment", fakeHeaders{"a@freedcamp.com", []string{"mx.google.com; ( dkim=pass header.i=@freedcamp.com"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SentBy(tt.h, "freedcamp.com"); got != tt.want {
				t.Errorf("SentBy = %v, want %v", got, tt.want)
			}
		})
	}
}

// brokenFrom reports a perfectly good address together with an error.
type brokenFrom struct{ fakeHeaders }

func (brokenFrom) Sender() (string, string, error) {
	return "", "a@freedcamp.com", errors.New("bad From header")
}

func TestSentByRejectsWhenFromHasAnError(t *testing.T) {
	h := brokenFrom{fakeHeaders{ar: []string{realisticAR}}}
	if SentBy(h, "freedcamp.com") {
		t.Error("SentBy accepted a message whose From header reported an error")
	}
}

func TestStripComments(t *testing.T) {
	tests := []struct{ in, want string }{
		{"a (b) c", "a  c"},
		{"a (b (nested) c) d", "a  d"},
		{`a (b \) still comment) c`, "a  c"},
		{"no comments", "no comments"},
		{"a (unterminated", "a "},
	}
	for _, tt := range tests {
		if got := stripComments(tt.in); got != tt.want {
			t.Errorf("stripComments(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
