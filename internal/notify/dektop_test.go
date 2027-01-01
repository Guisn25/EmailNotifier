package notify

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"plain", "hello", 20, "hello"},
		{"whitespace collapsed", "a \t\n  b", 20, "a b"},
		{"control characters become spaces", "a\x00b\x1bc\x7fd", 20, "a b c d"},
		{"line separators", "a\u2028b\u2029c", 20, "a b c"},
		{"bidi overrides removed", "user\u202Etxt.exe", 20, "usertxt.exe"},
		{"zero-width removed", "a\u200Bb\uFEFFc", 20, "abc"},
		{"invalid utf-8", "ok\xffend", 20, "ok\uFFFDend"},
		{"truncated by runes, not bytes", "ção ção ção", 5, "ção ..."},
		{"exactly at the limit", "12345", 5, "12345"},
		{"empty", "", 5, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clean(tt.in, tt.max); got != tt.want {
				t.Errorf("clean(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
			}
		})
	}
}

func TestSafeLink(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"https://freedcamp.com/view/1/tasks/2", true},
		{"http://freedcamp.com/x", false},
		{"javascript:alert(1)", false},
		{"https://", false},
		{`https://x.test/"onmouseover="evil`, false},
		{"https://x.test/<script>", false},
		{"https://x.test/a b", false},
		{"https://x.test/\n", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := safeLink(tt.in) != ""; got != tt.want {
			t.Errorf("safeLink(%q) accepted = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestBuildArgs(t *testing.T) {
	m := Message{
		Project: "-Evil <b>project</b> & co",
		Title:   "Task <script>x</script> was added",
		Lines:   []string{"1 added, 2 updated", "a\nb"},
		Link:    "https://freedcamp.com/view/1/tasks/2",
	}
	args := buildArgs(m)

	dashdash := slices.Index(args, "--")
	if dashdash < 0 || dashdash != len(args)-3 {
		t.Fatalf("want exactly two arguments after --, got args %q", args)
	}
	summary, body := args[dashdash+1], args[dashdash+2]

	if summary != "-Evil <b>project</b> & co" {
		t.Errorf("summary = %q: the summary is plain text, cleaned but not escaped", summary)
	}
	for _, want := range []string{
		"Task &lt;script&gt;x&lt;/script&gt; was added",
		"1 added, 2 updated",
		"a b",
		`<a href="https://freedcamp.com/view/1/tasks/2">Open in Freedcamp</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body %q does not contain %q", body, want)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Errorf("body contains unescaped markup: %q", body)
	}
}

func TestBuildArgsLimitsAndFallbacks(t *testing.T) {
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line"
	}
	args := buildArgs(Message{Title: "only a title", Lines: lines})
	summary, body := args[len(args)-2], args[len(args)-1]
	if summary != "only a title" {
		t.Errorf("summary = %q, want the title when there is no project", summary)
	}
	if n := strings.Count(body, "\n") + 1; n != maxBodyLines {
		t.Errorf("body has %d lines, want %d", n, maxBodyLines)
	}

	if got := buildArgs(Message{})[len(buildArgs(Message{}))-2]; got != "Freedcamp" {
		t.Errorf("empty message summary = %q, want a default", got)
	}

	// A digest-style message: the title repeats the project and must not be shown twice.
	args = buildArgs(Message{Project: "P", Title: "P", Lines: []string{"2 added"}})
	if body := args[len(args)-1]; body != "2 added" {
		t.Errorf("body = %q, want only the detail line", body)
	}
}

// TestDesktopSendRunsNotifySend puts a fake notify-send first on PATH and
// checks the arguments that really reach the process.
func TestDesktopSendRunsNotifySend(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\0' \"$@\" > \"$NOTIFY_TEST_OUT\"\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("NOTIFY_TEST_OUT", out)

	d, err := NewDesktop()
	if err != nil {
		t.Fatal(err)
	}
	m := Message{Project: "-P", Title: "t & <u>", Link: "https://freedcamp.com/view/1/tasks/2"}
	if err := d.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	want := buildArgs(m)
	if !slices.Equal(got, want) {
		t.Errorf("notify-send received\n %q\nwant\n %q", got, want)
	}
}

func TestNewDesktopWithoutNotifySend(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := NewDesktop(); err == nil {
		t.Error("expected an error when notify-send is not installed")
	}
}
