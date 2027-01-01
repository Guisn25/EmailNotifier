package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Guisn25/EmailNotifier/internal/filter"
	"github.com/Guisn25/EmailNotifier/internal/imap"
	"github.com/Guisn25/EmailNotifier/internal/notify"
	"github.com/Guisn25/EmailNotifier/internal/pipeline"
	"github.com/Guisn25/EmailNotifier/internal/store"
	"github.com/Guisn25/EmailNotifier/internal/watcher"
)

func main() {
	user := os.Getenv("IMAP_USER")
	pass := strings.ReplaceAll(os.Getenv("IMAP_APP_PASSWORD"), " ", "")
	if user == "" || pass == "" {
		log.Fatal("set IMAP_USER and IMAP_APP_PASSWORD")
	}
	if err := run(user, pass); err != nil {
		log.Fatal(err)
	}
}
func run(user, pass string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	statePath, err := stateFilePath()
	if err != nil {
		return err
	}

	desktop, err := notify.NewDesktop()
	if err != nil {
		return err
	}
	batcher := notify.NewBatcher(6*time.Second, desktop.Send, nil)
	defer batcher.Close()

	handle, err := pipeline.New(pipeline.Config{
		TrustedDomains: []string{"freedcamp.com", "mail.freedcamp.com"},
		Sink: func(ctx context.Context, n filter.Notification) error {
			return batcher.Send(ctx, notify.Message{
				Project: n.Project, Title: n.Title, Lines: n.Lines, Link: n.Link,
			})
		},
	})
	if err != nil {
		return err
	}

	w, err := watcher.New(watcher.Config{
		Connect: func(ctx context.Context) (watcher.Session, error) {
			c, err := imap.Dial(ctx, "imap.gmail.com:993")
			if err != nil {
				return nil, err
			}
			if err := c.Login(user, pass); err != nil {
				c.Close()
				return nil, fmt.Errorf("login: %w", err)
			}
			return c, nil
		},
		Store:    store.NewFileStore(statePath),
		StateKey: user + "/INBOX",
		Handle:   handle,
	})
	if err != nil {
		return err
	}
	return w.Run(ctx)
}

func stateFilePath() (string, error) {
	if p := os.Getenv("NOTIFIER_STATE_FILE"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "EmailNotifier", "state.json"), nil
}
