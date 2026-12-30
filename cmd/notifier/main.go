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

	"github.com/Guisn25/EmailNotifier/internal/filter"
	"github.com/Guisn25/EmailNotifier/internal/imap"
	"github.com/Guisn25/EmailNotifier/internal/mail"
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
		Handle: func(ctx context.Context, m watcher.Message) error {
			h, err := mail.ParseHeaders(m.Header)
			if err != nil {
				return err
			}
			if !filter.SentBy(h, "freedcamp.com") {
				return nil
			}
      raw, err := m.FetchBody(2 << 20)
      if err != nil {
        return err
      }
      msg, err := mail.ParseMessage(raw)
      if err != nil {
        return err
      }
      fmt.Printf("Freedcamp: %q (text %d, html %d bytes)\n", msg.Headers.Get("Subject"), len(msg.Text), len(msg.HTML))
			return nil
		},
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
