package filter

import (
	"reflect"
	"testing"
)

const instantFixture = `<!DOCTYPE html>
<html><head><title>Freedcamp</title>
<script type="application/ld+json">{ "@context": "http://schema.org", "@type": "EmailMessage",
 "action": { "@type": "ViewAction", "name": "View Task", "url": "https://freedcamp.com/view/1001/tasks/9002" } }</script>
<style>.button-a { color: red; }</style></head>
<body>
<span style="display:none">================= Reply Above =================</span>
<table><tr><td>
<img alt="" src="https://img.example.test/logo.png">
<a href="https://freedcamp.com/view/1001/tasks/9002">View Item &rarr;</a>
<img alt="Alice E." src="https://img.example.test/a.png">
<span>Subtask Write the schedule was added by Alice E.:</span>
Write the schedule<br>
<span>in <span>Example Group</span> / <span>Website Project</span> / <span>Task List</span> / <span>Launch plan</span></span><br><br>
<b>Assigned to:</b> Bob E.
<b>Due Date:</b> Not set
<b>Priority:</b> Low
<p>Schedule approved</p>
<a href="https://freedcamp.com/view/1001/tasks/9002"><span>View Item</span></a> or reply to add comment
<a href="https://freedcamp.com/notifications/disable/abc123">Unsubscribe from this item updates</a>
<a href="https://freedcamp.com/notifications/disable_all/abc123">turn instant email notifications off</a>
<p>For more detailed preferences see <a href="https://freedcamp.com/manage/account#notifications">My Account</a></p>
</td></tr></table></body></html>`

func TestClassifyNotifications(t *testing.T) {
	const digestSubject = "Daily Activity for yesterday - Sunday December 20th"
	tests := []struct {
		name    string
		subject string
		html    string
		want    []Notification
	}{
		{
			name:    "digest: one notification per project",
			subject: digestSubject,
			html:    digestFixture,
			want: []Notification{
				{Project: "Website Project", Title: "Website Project", Lines: []string{
					"1 added, 2 updated, 3 deleted",
					"Plan the launch meeting; Write the schedule; Review the handbook (+2 more)",
				}},
				{Project: "Human Resources", Title: "Human Resources", Lines: []string{
					"1 added",
					"Review new members",
				}},
			},
		},
		{
			name:    "instant: project from the subject, link from the body",
			subject: "[Website Project] Subtask Write the schedule was added by Alice E.",
			html:    instantFixture,
			want: []Notification{{
				Project: "Website Project",
				Title:   "Subtask Write the schedule was added by Alice E.",
				Link:    "https://freedcamp.com/view/1001/tasks/9002",
			}},
		},
		{
			name:    "unknown type: the whole subject, link if any",
			subject: "Something we have never seen",
			html:    instantFixture,
			want: []Notification{{
				Title: "Something we have never seen",
				Link:  "https://freedcamp.com/view/1001/tasks/9002",
			}},
		},
		{
			name:    "digest subject but unreadable body falls back to the subject",
			subject: digestSubject,
			html:    "<html><body>nothing useful</body></html>",
			want:    []Notification{{Title: digestSubject}},
		},
		{
			name:    "subject whitespace is collapsed",
			subject: "[A]   two \t spaces",
			html:    "",
			want:    []Notification{{Project: "A", Title: "two spaces"}},
		},
		{
			name:    "an empty bracket is not a project",
			subject: "[] hello",
			want:    []Notification{{Title: "[] hello"}},
		},
		{
			name:    "an unterminated bracket is not a project",
			subject: "[Website hello",
			want:    []Notification{{Title: "[Website hello"}},
		},
		{
			name:    "nothing at all still produces a notification",
			subject: "",
			want:    []Notification{{Title: fallbackTitle}},
		},
		{
			name:    "lookalike links are not offered",
			subject: "[P] x",
			html:    `<a href="https://freedcamp.com.evil.test/view/1/tasks/2">go</a><a href="javascript:alert(1)">x</a>`,
			want:    []Notification{{Project: "P", Title: "x"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Classify(tt.subject, tt.html)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Classify(%q) =\n %+v\nwant\n %+v", tt.subject, got, tt.want)
			}
		})
	}
}

func TestClassifyNeverReturnsNothing(t *testing.T) {
	inputs := [][2]string{
		{"", ""},
		{"Daily Activity", ""},
		{"Daily Activity", "<li>"},
		{"[", "<a href="},
		{"\x00\xff", "\x00\xff"},
	}
	for _, in := range inputs {
		got := Classify(in[0], in[1])
		if len(got) == 0 || got[0].Title == "" {
			t.Errorf("Classify(%q, %q) = %+v, want at least one notification with a title", in[0], in[1], got)
		}
	}
}
