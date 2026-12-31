package filter

import (
	"reflect"
	"strings"
	"testing"
)

const digestFixture = `<!DOCTYPE html>
<html><head><title>Freedcamp digest</title><style>td { color: #333; }</style></head>
<body>
<table><tr><td><h1>Freedcamp <a href="https://freedcamp.com">go to Freedcamp &rarr;</a></h1></td></tr></table>
<table><tr><td>
<h2>Example Group</h2>
<h2>Website Project</h2>
<h3>Tasks</h3>
<ul>
<li><table><tr><td>
  <span>Plan the launch meeting</span>
  <a href="https://freedcamp.com/view/1001/tasks/9001">&rarr;</a>
  <p><a href="https://meet.example.test/abc-defg">meet.example.test/abc-defg</a></p>
  <img alt="Alice Example" src="https://img.example.test/a.png">
  <b><span>Sun</span><span>8:31 PM</span></b>
  Task Plan the launch meeting has been deleted.
  <b>Due Date:</b> Dec 18, 2026
  <b>Assigned to:</b> Everyone
  <b>Status:</b> Completed
</td></tr></table></li>
<li>
  <span>Write the schedule</span>
  <span>Subtask of Launch plan</span>
  <a href="https://freedcamp.com/view/1001/tasks/9002">&rarr;</a>
  <p>Schedule approved</p>
  <img alt="Alice Example" src="https://img.example.test/a.png">
  <b><span>Sun</span><span>8:31 PM</span></b>
  Subtask Write the schedule has been deleted.
  <b>Priority:</b> Low
  <b>Assigned to:</b> bob@example.test
</li>
<li>
  <span>Review the handbook</span>
  <a href="https://freedcamp.com/view/1001/tasks/9003">&rarr;</a>
  <img alt="Alice Example" src="https://img.example.test/a.png">
  <b><span>Sun</span><span>8:31 PM</span></b>
  Task Review the handbook has been deleted.
  <img alt="Bob Example" src="https://img.example.test/b.png">
  <b><span>Sun</span><span>8:39 PM</span></b>
  Bob Example updated a task.
</li>
<li>
  <span>Fix &lt;b&gt;urgent&lt;/b&gt; &amp; more</span>
  <a href="https://freedcamp.com/view/1001/tasks/9004">&rarr;</a>
  <img alt="Bob Example" src="https://img.example.test/b.png">
  <b><span>Sun</span><span>9:02 PM</span></b>
  <b>Bob Example</b> has added a new task.
</li>
<li>
  <span>Offsite link only</span>
  <a href="https://freedcamp.com.evil.test/view/1001/tasks/9005">&rarr;</a>
  <img alt="Bob Example" src="https://img.example.test/b.png">
  <b><span>Sun</span><span>9:10 PM</span></b>
  Bob Example updated a task.
</li>
</ul>
<h2>Human Resources</h2>
<h3>Tasks</h3>
<ul>
<li>
  <span>Review new members</span>
  <a href="https://freedcamp.com/view/1002/tasks/9100">&rarr;</a>
  <img alt="Carol Example" src="https://img.example.test/c.png">
  <b><span>Sun</span><span>11:30 AM</span></b>
  Carol Example has added a new task.
</li>
</ul>
<p>To change your notification settings, <a href="https://freedcamp.com/settings">click here</a></p>
</td></tr></table></body></html>`

func TestParseDigest(t *testing.T) {
	got, err := ParseDigest(digestFixture)
	if err != nil {
		t.Fatal(err)
	}
	want := &Digest{Projects: []Project{
		{Name: "Website Project", ID: "1001", Items: []Item{
			{
				Section: "Tasks", Title: "Plan the launch meeting",
				Link:        "https://freedcamp.com/view/1001/tasks/9001",
				Description: "meet.example.test/abc-defg",
				Meta:        map[string]string{"Due Date": "Dec 18, 2026", "Assigned to": "Everyone", "Status": "Completed"},
				Events: []Event{{Kind: KindDeleted, Actor: "Alice Example", When: "Sun 8:31 PM",
					Sentence: "Task Plan the launch meeting has been deleted."}},
			},
			{
				Section: "Tasks", Title: "Write the schedule", Parent: "Launch plan",
				Link:        "https://freedcamp.com/view/1001/tasks/9002",
				Description: "Schedule approved",
				Meta:        map[string]string{"Priority": "Low", "Assigned to": "bob@example.test"},
				Events: []Event{{Kind: KindDeleted, Actor: "Alice Example", When: "Sun 8:31 PM",
					Sentence: "Subtask Write the schedule has been deleted."}},
			},
			{
				Section: "Tasks", Title: "Review the handbook",
				Link: "https://freedcamp.com/view/1001/tasks/9003",
				Events: []Event{
					{Kind: KindDeleted, Actor: "Alice Example", When: "Sun 8:31 PM", Sentence: "Task Review the handbook has been deleted."},
					{Kind: KindUpdated, Actor: "Bob Example", When: "Sun 8:39 PM", Sentence: "Bob Example updated a task."},
				},
			},
			{
				Section: "Tasks", Title: "Fix <b>urgent</b> & more", // returned as plain text, never interpreted
				Link: "https://freedcamp.com/view/1001/tasks/9004",
				Events: []Event{{Kind: KindAdded, Actor: "Bob Example", When: "Sun 9:02 PM",
					Sentence: "has added a new task."}}, // the bold name was split off the sentence
			},
			{
				Section: "Tasks", Title: "Offsite link only", Link: "", // lookalike host is rejected
				Events: []Event{{Kind: KindUpdated, Actor: "Bob Example", When: "Sun 9:10 PM",
					Sentence: "Bob Example updated a task."}},
			},
		}},
		{Name: "Human Resources", ID: "1002", Items: []Item{
			{
				Section: "Tasks", Title: "Review new members",
				Link: "https://freedcamp.com/view/1002/tasks/9100",
				Events: []Event{{Kind: KindAdded, Actor: "Carol Example", When: "Sun 11:30 AM",
					Sentence: "Carol Example has added a new task."}},
			},
		}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed digest differs.\n got: %+v\nwant: %+v", got, want)
	}
}

func TestEventCount(t *testing.T) {
	d, err := ParseDigest(digestFixture)
	if err != nil {
		t.Fatal(err)
	}
	p := d.Projects[0]
	if p.EventCount(KindDeleted) != 3 || p.EventCount(KindUpdated) != 2 || p.EventCount(KindAdded) != 1 {
		t.Errorf("counts = deleted %d, updated %d, added %d; want 3, 2, 1",
			p.EventCount(KindDeleted), p.EventCount(KindUpdated), p.EventCount(KindAdded))
	}
}

func TestTaskLink(t *testing.T) {
	tests := []struct {
		href   string
		wantID string // "" means rejected
	}{
		{"https://freedcamp.com/view/3796854/tasks/74734992", "3796854"},
		{"http://freedcamp.com/view/1/tasks/2", ""},
		{"https://freedcamp.com.evil.test/view/1/tasks/2", ""},
		{"https://evilfreedcamp.com/view/1/tasks/2", ""},
		{"https://freedcamp.com/view/1/tasks/2/../../x", ""},
		{"https://freedcamp.com/view/1/tasks/2?next=https://evil.test", ""},
		{"https://freedcamp.com/view/abc/tasks/2", ""},
		{"https://freedcamp.com/view/1/tasks/2\n", ""},
		{"javascript:alert(1)", ""},
		{"", ""},
	}
	for _, tt := range tests {
		link, id, ok := taskLink(tt.href)
		if ok != (tt.wantID != "") || id != tt.wantID || (ok && link != tt.href) {
			t.Errorf("taskLink(%q) = (%q, %q, %v), want id %q", tt.href, link, id, ok, tt.wantID)
		}
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		sentence string
		want     EventKind
	}{
		{"Task Fix it has been deleted.", KindDeleted},
		{"Subtask Fix it has been deleted.", KindDeleted},
		{"Ana Souza has added a new task.", KindAdded},
		{"Ana Souza updated a task.", KindUpdated},
		{"Ana Souza commented on a task.", KindOther},
		{"", KindOther},
		// a user-controlled title that imitates another kind must not win over the real ending
		{"Task Ana has added a new thing has been deleted.", KindDeleted},
	}
	for _, tt := range tests {
		if got := classify(tt.sentence); got != tt.want {
			t.Errorf("classify(%q) = %v, want %v", tt.sentence, got, tt.want)
		}
	}
}

func TestParseDigestRobustness(t *testing.T) {
	for _, in := range []string{"", "not html at all", "<html><body><h2>Project</h2></body></html>", "<li>", "<li><li><li>"} {
		d, err := ParseDigest(in)
		if err != nil {
			t.Errorf("ParseDigest(%q) error: %v", in, err)
			continue
		}
		if in != "<li>" && in != "<li><li><li>" && len(d.Projects) != 0 {
			t.Errorf("ParseDigest(%q) found projects in a body with no items", in)
		}
	}

	if _, err := ParseDigest(strings.Repeat("<div>", maxDOMDepth+50)); err == nil {
		t.Error("deeply nested HTML should be an error")
	}
	if _, err := ParseDigest(strings.Repeat("<li><span>x</span>", maxItems+1)); err == nil {
		t.Error("more than maxItems items should be an error")
	}
}
