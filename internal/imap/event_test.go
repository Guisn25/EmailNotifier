package imap

import "testing"

func TestParseEvent(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		want   Event
		wantOK bool
	}{
		{"exists", "* 1235 EXISTS", Event{Kind: EventExists, N: 1235}, true},
		{"expunge", "* 12 EXPUNGE", Event{Kind: EventExpunge, N: 12}, true},
		{"bye with text", "* BYE server shutting down", Event{Kind: EventBye, Text: "server shutting down"}, true},
		{"bye without text", "* BYE", Event{Kind: EventBye}, true},
		{"case-insensitive", "* 3 exists", Event{Kind: EventExists, N: 3}, true},
		{"fetch is not an event", `* 9 FETCH (FLAGS (\Seen))`, Event{}, false},
		{"recent is not an event", "* 0 RECENT", Event{}, false},
		{"exists without number", "* abc EXISTS", Event{}, false},
		{"number overflows", "* 99999999999 EXISTS", Event{}, false},
		{"empty", "* ", Event{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseEvent(tt.line)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("parseEvent(%q) = (%+v, %v), want (%+v, %v)", tt.line, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
