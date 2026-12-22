package imap

import "fmt"

// Produces unique tags
type tagGen struct {
	n uint64
}

// Return next tag
func (g *tagGen) Next() string {
	g.n++
	return fmt.Sprintf("A%04d", g.n)
}
