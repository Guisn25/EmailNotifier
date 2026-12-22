package imap

import "strings"

// Result of a command that completed with OK
type Response struct {
	Untagged []string //untagged lines ("* ...")
	Text     string   //text after "OK" on tagged line
}

// Checks the tags, if it completes returns status and text
func parseTagged(line, tag string) (status, text string, ok bool) {
	rest, found := strings.CutPrefix(line, tag+" ")
	if !found {
		return "", "", false
	}
	status, text, _ = strings.Cut(rest, " ")
	return strings.ToUpper(status), text, true
}
