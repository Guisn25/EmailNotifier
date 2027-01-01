package notify

import "context"

type Message struct {
	Project string
	Title   string
	Lines   []string
	Link    string
}

type Sender func(ctx context.Context, m Message) error
