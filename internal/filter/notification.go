package filter

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

type Notification struct {
	Project string
	Title   string
	Lines   []string
	Link    string
}

const (
	fallbackTitle  = "Freedcamp notification"
	maxTitlesShown = 3
)

var projectPrefixRE = regexp.MustCompile(`^\[([^\]]{1,100})\]\s+(.+)$`)

// Turns email into notifications
func Classify(subject, htmlBody string) []Notification {
	subject = collapse(subject)

	if isDigestSubject(subject) {
		if d, err := ParseDigest(htmlBody); err == nil && len(d.Projects) > 0 {
			return digestNotifications(d)
		}
	}

	n := Notification{Title: subject, Link: firstTaskLink(htmlBody)}
	if m := projectPrefixRE.FindStringSubmatch(subject); m != nil {
		n.Project, n.Title = m[1], m[2]
	}
	if n.Title == "" {
		n.Title = fallbackTitle
	}
	return []Notification{n}
}

func isDigestSubject(subject string) bool {
	return strings.HasPrefix(strings.ToLower(subject), "daily activity")
}

func firstTaskLink(htmlBody string) string {
	doc, err := html.Parse(strings.NewReader(htmlBody))
	if err != nil {
		return ""
	}
	var toks []token
	if err := tokenize(doc, 0, &toks); err != nil {
		return ""
	}
	for _, t := range toks {
		if t.kind == tokLink {
			if link, _, ok := taskLink(t.text); ok {
				return link
			}
		}
	}
	return ""
}

func digestNotifications(d *Digest) []Notification {
	out := make([]Notification, 0, len(d.Projects))
	for _, p := range d.Projects {
		title := p.Name
		if title == "" {
			title = fallbackTitle
		}
		out = append(out, Notification{Project: p.Name, Title: title, Lines: digestLines(p)})
	}
	return out
}

// Summarizes a project
func digestLines(p Project) []string {
	var parts []string
	for _, c := range []struct {
		kind EventKind
		word string
	}{
		{KindAdded, "added"}, {KindUpdated, "updated"}, {KindDeleted, "deleted"}, {KindOther, "other"},
	} {
		if n := p.EventCount(c.kind); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, c.word))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%d items", len(p.Items)))
	}
	lines := []string{strings.Join(parts, ", ")}

	var titles []string
	seen := map[string]bool{}
	for _, it := range p.Items {
		if it.Title != "" && !seen[it.Title] {
			seen[it.Title] = true
			titles = append(titles, it.Title)
		}
	}
	if len(titles) > 0 {
		shown := titles[:min(len(titles), maxTitlesShown)]
		line := strings.Join(shown, "; ")
		if extra := len(titles) - len(shown); extra > 0 {
			line += fmt.Sprintf(" (+%d more)", extra)
		}
		lines = append(lines, line)
	}
	return lines
}
