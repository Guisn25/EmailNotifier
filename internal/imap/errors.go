package imap

// Returns when server answers NO or BAD
type CommandError struct {
	Status string //"NO" or "BAD"
	Text   string //humam-readable text
}

func (e *CommandError) Error() string {
	return "imap: server replied " + e.Status + ": " + e.Text
}
