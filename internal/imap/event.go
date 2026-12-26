package imap

import "strings"

//Identifies a kind of unsolicited server notifications
type EventKind int 

const(
  EventExists   EventKind = iota + 1
  EventExpunge
  EventBye
)

type Event struct{
  Kind  EventKind
  N     uint32
  Text  string
}

//Recognizes the untagged lines we puclish as events
func parseEvent(line string) (Event, bool){
  first, rest, _ := strings.Cut(strings.TrimPrefix(line, "* "), " ")
  if strings.EqualFold(first, "BYE") {
    return Event{Kind: EventBye, Text: rest}, true
  }
  n, err := parseUint32(first)
  if err != nil {
    return Event{}, false
  }
  switch strings.ToUpper(rest) {
  case "EXISTS":
    return Event{Kind: EventExists, N: n}, true
  case "EXPUNGE":
    return Event{Kind: EventExpunge, N: n}, true
  }
  return Event{}, false
}
