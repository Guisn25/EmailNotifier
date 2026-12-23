package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/Guisn25/EmailNotifier/internal/imap"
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
	client, err := imap.Dial(context.Background(), "imap.gmail.com:993")
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.Login(user, pass); err != nil {
		return err
	}
	fmt.Println("logged in")

  mb, err := client.Examine("INBOX")
  if err != nil {
    return err
  }
  fmt.Printf("%+v\n", *mb)

	if err := client.Logout(); err != nil {
		return err
	}
	fmt.Println("logged out")

	return nil
}
