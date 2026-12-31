package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Guisn25/EmailNotifier/internal/filter"
	"github.com/Guisn25/EmailNotifier/internal/imap"
	"github.com/Guisn25/EmailNotifier/internal/watcher"
)

const (
	arFreedcamp = "mx.google.com; dkim=pass header.i=@freedcamp.com header.s=s1 header.b=abc; spf=pass (google.com: ok) smtp.mailfrom=x@mailer.freedcamp.com"
	arMail      = "mx.google.com; dkim=pass header.i=@mail.freedcamp.com header.s=s1 header.b=abc; dmarc=pass (p=NONE) header.from=mail.freedcamp.com"

	instantHTML = `<html><body>
<a href="https://freedcamp.com/view/1001/tasks/9002">View Item</a>
<a href="https://freedcamp.com/notifications/disable/abc123">Unsubscribe</a>
</body></html>`

	digestHTML = `<html><body>
<h2>Website Project</h2><h3>Tasks</h3>
<ul><li><span>Plan it</span><a href="https://freedcamp.com/view/1001/tasks/9001">&rarr;</a>
<img alt="Alice E."><b><span>Sun</span><span>8:31 PM</span></b>Task Plan it has been deleted.</li></ul>
<h2>Human Resources</h2><h3>Tasks</h3>
<ul><li><span>Review</span><a href="https://freedcamp.com/view/1002/tasks/9100">&rarr;</a>
<img alt="Carol E."><b><span>Sun</span><span>9:00 AM</span></b>Carol E. has added a new task.</li></ul>
</body></html>`
)

func header(from, auth, subject string) []byte {
	return []byte("From: " + from + "\r\nSubject: " + subject + "\r\nAuthentication-Results: " + auth + "\r\n\r\n")
}

func rawHTML(body string) []byte {
	return []byte("Content-Type: text/html; charset=UTF-8\r\n\r\n" + body)
}

// harness builds the handler with a recording sink and counts body fetches.
type harness struct {
	t       *testing.T
	handler watcher.Handler
	got     []filter.Notification
	sinkErr func(filter.Notification) error
	fetches int
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t}
	handler, err := New(Config{
		TrustedDomains: []string{"freedcamp.com", "mail.freedcamp.com"},
		Sink: func(ctx context.Context, n filter.Notification) error {
			h.got = append(h.got, n)
			if h.sinkErr != nil {
				return h.sinkErr(n)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.handler = handler
	return h
}

// run feeds one message whose body fetch returns (body, fetchErr).
func (h *harness) run(header []byte, body []byte, fetchErr error) error {
	h.t.Helper()
	msg := watcher.NewMessage(1, header, func(maxSize int) ([]byte, error) {
		h.fetches++
		return body, fetchErr
	})
	return h.handler(context.Background(), msg)
}

func TestStrangersAreIgnoredWithoutDownloadingTheBody(t *testing.T) {
	h := newHarness(t)
	for name, hdr := range map[string][]byte{
		"no authentication":  []byte("From: Freedcamp <do-not-reply@freedcamp.com>\r\nSubject: hi\r\n\r\n"),
		"other domain":       header("a@evil.test", arFreedcamp, "hi"),
		"unlisted subdomain": header("a@other.freedcamp.com", arFreedcamp, "hi"),
	} {
		if err := h.run(hdr, rawHTML(instantHTML), nil); err != nil {
			t.Errorf("%s: unexpected error %v", name, err)
		}
	}
	if len(h.got) != 0 || h.fetches != 0 {
		t.Errorf("sink got %d notifications and the body was fetched %d times, want 0 and 0", len(h.got), h.fetches)
	}
}

func TestInstantNotification(t *testing.T) {
	h := newHarness(t)
	hdr := header("Freedcamp <reply-to-add@mail.freedcamp.com>", arMail, "[Website Project] Subtask Write the schedule was added by Alice E.")
	if err := h.run(hdr, rawHTML(instantHTML), nil); err != nil {
		t.Fatal(err)
	}
	want := filter.Notification{
		Project: "Website Project",
		Title:   "Subtask Write the schedule was added by Alice E.",
		Link:    "https://freedcamp.com/view/1001/tasks/9002",
	}
	if len(h.got) != 1 || h.got[0].Project != want.Project || h.got[0].Title != want.Title || h.got[0].Link != want.Link {
		t.Errorf("got %+v, want %+v", h.got, want)
	}
	if h.fetches != 1 {
		t.Errorf("body fetched %d times, want 1", h.fetches)
	}
}

func TestDigestGivesOneNotificationPerProject(t *testing.T) {
	h := newHarness(t)
	hdr := header("Freedcamp <do-not-reply@freedcamp.com>", arFreedcamp, "Daily Activity for yesterday - Sunday December 20th")
	if err := h.run(hdr, rawHTML(digestHTML), nil); err != nil {
		t.Fatal(err)
	}
	if len(h.got) != 2 || h.got[0].Title != "Website Project" || h.got[1].Title != "Human Resources" {
		t.Errorf("got %+v", h.got)
	}
}

func TestFallbacksStillNotify(t *testing.T) {
	hdr := header("Freedcamp <reply-to-add@mail.freedcamp.com>", arMail, "[P] something happened")
	tests := []struct {
		name     string
		body     []byte
		fetchErr error
	}{
		{"message too large", nil, imap.ErrMessageTooLarge},
		{"body cannot be decoded", []byte("Content-Type: multipart/mixed\r\n\r\nx"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			if err := h.run(hdr, tt.body, tt.fetchErr); err != nil {
				t.Fatal(err)
			}
			if len(h.got) != 1 || h.got[0].Title != "something happened" || h.got[0].Project != "P" {
				t.Errorf("got %+v, want a notification built from the subject", h.got)
			}
		})
	}
}

func TestMessageDeletedMeanwhileIsSkipped(t *testing.T) {
	h := newHarness(t)
	hdr := header("a@freedcamp.com", arFreedcamp, "x")
	if err := h.run(hdr, nil, imap.ErrNoSuchMessage); err != nil || len(h.got) != 0 {
		t.Errorf("err = %v, notifications = %d; want nil and 0", err, len(h.got))
	}
}

func TestConnectionErrorIsReturnedForRetry(t *testing.T) {
	h := newHarness(t)
	boom := errors.New("connection reset")
	hdr := header("a@freedcamp.com", arFreedcamp, "x")
	if err := h.run(hdr, nil, boom); !errors.Is(err, boom) || len(h.got) != 0 {
		t.Errorf("err = %v, notifications = %d; want the connection error and 0", err, len(h.got))
	}
}

func TestSinkFailureDoesNotStopTheOthers(t *testing.T) {
	h := newHarness(t)
	h.sinkErr = func(n filter.Notification) error {
		if strings.HasPrefix(n.Title, "Website") {
			return errors.New("popup service unavailable")
		}
		return nil
	}
	hdr := header("a@freedcamp.com", arFreedcamp, "Daily Activity for yesterday - Sunday")
	err := h.run(hdr, rawHTML(digestHTML), nil)
	if err == nil {
		t.Error("expected the sink error to be reported")
	}
	if len(h.got) != 2 {
		t.Errorf("sink saw %d notifications, want both attempted", len(h.got))
	}
}
