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

	uids, err := client.UIDSearch(imap.SearchCriteria{From: "freedcamp"})
	if err != nil {
		return err
	}
	fmt.Printf("freedcamp messages: %d\n", len(uids))
	if n := len(uids); n > 0 {
		fmt.Println("latest UID:", uids[n-1])
	}

	fresh, err := client.UIDSearch(imap.SearchCriteria{MinUID: mb.UIDNext})
	if err != nil {
		return err
	}
	fmt.Println("messages newer than UIDNEXT:", len(fresh)) //expect 0

	if n := len(uids); n > 0 {
		recent := uids[max(0, n-3):]
		msgs, err := client.UIDFetchHeaders(recent)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			fmt.Printf("UID %d (seq %d): \n%q\n\n", m.UID, m.SeqNum, m.Header)
		}
	}

	if err := client.Logout(); err != nil {
		return err
	}
	fmt.Println("logged out")

	return nil
}
