package filter

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

type EventKind int

const (
	KindOther EventKind = iota
	KindAdded
	KindUpdated
	KindDeleted
)

type Event struct {
	Kind     EventKind
	Actor    string
	When     string
	Sentence string
}

type Item struct {
	Section     string
	Title       string
	Parent      string
	Link        string
	Description string
	Meta        map[string]string
	Events      []Event
}

type Project struct {
	Name  string
	ID    string
	Items []Item
}

type Digest struct {
	Projects []Project
}

func (p Project) EventCount(kind EventKind) int {
	n := 0
	for _, it := range p.Items {
		for _, ev := range it.Events {
			if ev.Kind == kind {
				n++
			}
		}
	}
	return n
}

const (
	maxDOMDepth = 200
	maxItems    = 2000
)

var (
	timeRE     = regexp.MustCompile(`^(Mon|Tue|Wed|Thu|Fri|Sat|Sun) \d{1,2}:\d{2} [AP]M$`)
	taskLinkRE = regexp.MustCompile(`^https://freedcamp\.com/view/(\d+)/tasks/(\d+)$`)
)

// Extracts the activity listed in the body of a digest
func ParseDigest(htmlBody string) (*Digest, error) {
	doc, err := html.Parse(strings.NewReader(htmlBody))
	if err != nil {
		return nil, fmt.Errorf("filter: parse digest html: %w", err)
	}
	var toks []token
	if err := tokenize(doc, 0, &toks); err != nil {
		return nil, err
	}
	return assemble(toks)
}

type tokKind int

const (
	tokH2 tokKind = iota
	tokH3
	tokItemStart
	tokItemEnd
	tokImg
	tokLink
	tokBold
	tokSpan
	tokPara
	tokText
)

type token struct {
	kind tokKind
	text string
}

func tokenize(n *html.Node, depth int, out *[]token) error {
	if depth > maxDOMDepth {
		return errors.New("filter: digest HTML nested too deeply")
	}
	switch n.Type {
	case html.TextNode:
		if s := collapse(n.Data); s != "" {
			*out = append(*out, token{tokText, s})
		}
		return nil
	case html.ElementNode:
		switch n.Data {
		case "script", "style", "head", "h1":
			return nil
		case "h2":
			*out = append(*out, token{tokH2, textOf(n)})
			return nil
		case "h3":
			*out = append(*out, token{tokH3, textOf(n)})
      return nil
		case "img":
			if alt := collapse(attr(n, "alt")); alt != "" {
				*out = append(*out, token{tokImg, alt})
			}
			return nil
		case "a":
			*out = append(*out, token{tokLink, strings.TrimSpace(attr(n, "href"))})
			return nil
		case "b", "strong":
			*out = append(*out, token{tokBold, textOf(n)})
			return nil
		case "span":
			*out = append(*out, token{tokSpan, textOf(n)})
			return nil
		case "p":
			*out = append(*out, token{tokPara, textOf(n)})
			return nil
		case "li":
			*out = append(*out, token{kind: tokItemStart})
			if err := tokenizeChildren(n, depth, out); err != nil {
				return err
			}
			*out = append(*out, token{kind: tokItemEnd})
			return nil
		}
	}
	return tokenizeChildren(n, depth, out)
}

func tokenizeChildren(n *html.Node, depth int, out *[]token) error {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if err := tokenize(c, depth+1, out); err != nil {
			return err
		}
	}
	return nil
}

// Reads token string with a state machine
func assemble(toks []token) (*Digest, error) {
	d := &Digest{}
	var (
		h2, section  string
		pi           = -1
		inItem       bool
		itemProject  string
		item         Item
		cur          Event
		haveEv       bool
		wantSentence bool
		label        string
		count        int
	)
	flush := func() {
		if haveEv {
			cur.Kind = classify(cur.Sentence)
			item.Events = append(item.Events, cur)
		}
		cur, haveEv, wantSentence = Event{}, false, false
	}

	for _, t := range toks {
		switch t.kind {
		case tokH2:
			h2, pi = t.text, -1
		case tokH3:
			section = t.text
		case tokItemStart:
			inItem, item, itemProject = true, Item{Section: section}, ""
			cur, haveEv, wantSentence, label = Event{}, false, false, ""
		case tokItemEnd:
			if !inItem {
				continue
			}
			flush()
			inItem = false
			count++
			if count > maxItems {
				return nil, fmt.Errorf("filter: digest has more than %d items", maxItems)
			}
			if pi < 0 {
				d.Projects = append(d.Projects, Project{Name: h2})
				pi = len(d.Projects) - 1
			}
			p := &d.Projects[pi]
			if p.ID == "" {
				p.ID = itemProject
			}
			p.Items = append(p.Items, item)
		case tokImg:
			if inItem {
				flush()
				cur, haveEv = Event{Actor: t.text}, true
			}
		case tokLink:
			if inItem && item.Link == "" {
				if link, project, ok := taskLink(t.text); ok {
					item.Link, itemProject = link, project
				}
			}
		case tokSpan:
			if !inItem {
				continue
			}
			if parent, ok := strings.CutPrefix(t.text, "Subtask of "); ok {
				item.Parent = parent
			} else if item.Title == "" {
				item.Title = t.text
			}
		case tokPara:
			if inItem && item.Description == "" {
				item.Description = t.text
			}
		case tokBold:
			if !inItem {
				continue
			}
			switch {
			case timeRE.MatchString(t.text):
				if !haveEv || cur.When != "" {
					flush()
					haveEv = true
				}
				cur.When = t.text
				wantSentence = true
			case strings.HasSuffix(t.text, ":"):
				label, wantSentence = strings.TrimSpace(strings.TrimSuffix(t.text, ":")), false
			}
		case tokText:
			if !inItem {
				continue
			}
			switch{
			case label != "":
				if item.Meta == nil {
					item.Meta = map[string]string{}
				}
				item.Meta[label] = t.text
				label = ""
			case wantSentence && haveEv:
				cur.Sentence, wantSentence = t.text, false
			}
		}
	}
	return d, nil
}

// Decides what kind of event a sentence describes
func classify(sentence string) EventKind {
	s := strings.ToLower(sentence)
	switch {
	case strings.HasSuffix(s, "has been deleted."):
		return KindDeleted
	case strings.Contains(s, "has added a new"):
		return KindAdded
	case strings.Contains(s, "updated a"):
		return KindUpdated
	}
	return KindOther
}

func taskLink(href string) (link, projectID string, ok bool) {
	m := taskLinkRE.FindStringSubmatch(href)
	if m == nil {
		return "", "", false
	}
	return href, m[1], true
}

func textOf(n *html.Node) string {
	var b strings.Builder
	appendText(n, 0, &b)
	return collapse(b.String())
}

func appendText(n *html.Node, depth int, b *strings.Builder) {
	if depth > maxDOMDepth {
		return
	}
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
		b.WriteByte(' ')
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		appendText(c, depth+1, b)
	}
}

func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
