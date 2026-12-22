package main

import(
  "context"
  "fmt"
  "log"
  "strings"

  "github.com/Guisn25/EmailNotifier/internal/imap"
)

func main(){
  ctx := context.Background()

  conn, err := imap.Dial(ctx, "imap.gmail.com:993")
  if err != nil {
    log.Fatal(err)
  }
  defer conn.Close()

  greeting, err := conn.ReadLine()
  if err != nil {
    log.Fatal(err)
  }
  fmt.Println("S:", greeting)

  const tag = "A0001"
  if err := conn.WriteLine(tag + " CAPABILITY"); err != nil {
    log.Fatal(err)
  }

  for {
    line, err := conn.ReadLine()
    if err != nil {
      log.Fatal(err)
    }
    fmt.Println("S:", line)
    if strings.HasPrefix(line, tag+" "){
      break
    }
  }
}
