package notify

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	appName        = "Freedcamp notifier"
	expireMillis   = 10000
	maxSummaryRune = 80
	maxLinesRunes  = 120
	maxBodyLines   = 5
)

type Desktop struct {
	path    string
	timeout time.Duration
}

func NewDesktop() (*Desktop, error) {
	p, err := exec.LookPath("notify-send")
	if err != nil {
		return nil, fmt.Errorf("notift: notify-send not found (install libnotify): %w", err)
	}
	return &Desktop{path: p, timeout: 5 * time.Second}, nil
}

func (d *Desktop) Send(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, d.path, buildArgs(m)...).CombinedOutput()
	if err != nil {
		if len(out) > 200 {
			out = out[:200]
		}
		return fmt.Errorf("notify: notify-send failed: %w (output: %q)", err, out)
	}
	return nil
}

func buildArgs(m Message) []string {
	summary := clean(m.Project, maxSummaryRune)
	var lines []string
	if summary == "" {
		summary = clean(m.Title, maxSummaryRune)
	} else if t := clean(m.Title, maxLinesRunes); t != "" && t != summary {
		lines = append(lines, t)
	}
	for _, l := range m.Lines {
		if c := clean(l, maxLinesRunes); c != "" {
			lines = append(lines, c)
		}
	}
	if len(lines) > maxBodyLines {
		lines = lines[:maxBodyLines]
	}
	for i := range lines {
		lines[i] = markupEscaper.Replace(lines[i])
	}
	if link := safeLink(m.Link); link != "" {
		lines = append(lines, `<a href="`+markupEscaper.Replace(link)+`">Open in Freedcamp</a>`)
	}
	if summary == "" {
		summary = "Freedcamp"
	}
	return []string{
		"--app-name=" + appName,
		"--expire-time=" + strconv.Itoa(expireMillis),
		"--",
		summary,
		strings.Join(lines, "\n"),
	}
}

var markupEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func clean(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		switch {
		case isInvisible(r):
			return -1
		case unicode.IsControl(r), r == '\u2028', r == '\u2029':
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "..."
	}
	return s
}

func isInvisible(r rune) bool {
	return r == '\u061C' || r == '\u200B' || r == '\u200E' || r == '\u200F' || (r >= '\u202A' && r <= '\u202E') || r == '\u2060' || (r >= '\u2066' && r <= '\u2069') || r == '\uFEFF'
}

func safeLink(s string) string {
	if strings.ContainsAny(s, "\"'<>\\ \t\r\r") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return s
}
