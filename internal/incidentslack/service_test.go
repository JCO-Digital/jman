package incidentslack

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/slack-go/slack/slackevents"
)

// fakeAPI records what the service asks of Slack.
type fakeAPI struct {
	mu       sync.Mutex
	calls    []string
	taken    map[string]bool
	history  map[string][]Message
	nextTS   int
	users    []User
	archived map[string]bool
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		taken:    map[string]bool{},
		history:  map[string][]Message{},
		archived: map[string]bool{},
		users: []User{
			{ID: "UALICE", Name: "alice", RealName: "Alice A"},
			{ID: "UEXT", Name: "ext", RealName: "Ext Partner"},
		},
	}
}

func (f *fakeAPI) record(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeAPI) AuthTest(ctx context.Context) (string, string, error) {
	return "UBOT", "https://example.slack.com/", nil
}
func (f *fakeAPI) CreatePrivateChannel(ctx context.Context, name string) (string, error) {
	if f.taken[name] {
		return "", ErrNameTaken
	}
	f.record("create %s", name)
	return "C" + strings.ToUpper(strings.ReplaceAll(name, "-", "")), nil
}
func (f *fakeAPI) Invite(ctx context.Context, ch, user string) error {
	f.record("invite %s %s", ch, user)
	return nil
}
func (f *fakeAPI) Archive(ctx context.Context, ch string) error {
	f.record("archive %s", ch)
	return nil
}
func (f *fakeAPI) Unarchive(ctx context.Context, ch string) error {
	f.record("unarchive %s", ch)
	return nil
}
func (f *fakeAPI) Post(ctx context.Context, ch, text string) (string, error) {
	f.record("post %s %s", ch, text)
	f.nextTS++
	return fmt.Sprintf("1800000000.%06d", f.nextTS), nil
}
func (f *fakeAPI) History(ctx context.Context, ch, oldest string) ([]Message, error) {
	var out []Message
	for _, m := range f.history[ch] {
		if m.TS >= oldest {
			out = append(out, m)
		}
	}
	return out, nil
}
func (f *fakeAPI) OpenDM(ctx context.Context, user string) (string, error) { return "D" + user, nil }
func (f *fakeAPI) Users(ctx context.Context) ([]User, error)               { return f.users, nil }

func (f *fakeAPI) takeCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

// setup gives the tests a database and a running service on a fake Slack
// whose queued changes run when drain is called.
func setup(t *testing.T) (*Service, *fakeAPI, func()) {
	t.Helper()
	dir := t.TempDir()
	old := config.RunData.DataDir
	config.RunData.DataDir = dir
	if err := db.InitAPI(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		os.RemoveAll(dir)
		config.RunData.DataDir = old
		current.Store(nil)
	})
	f := newFakeAPI()
	s, err := newService(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	current.Store(s)
	drain := func() {
		for {
			select {
			case job := <-s.jobs:
				job(context.Background())
			default:
				return
			}
		}
	}
	return s, f, drain
}

func openIncident(t *testing.T, title string) *models.MajorIncident {
	t.Helper()
	inc := &models.MajorIncident{
		Title: title, Severity: "critical", Lead: "alice", CreatedBy: "bob",
		Members: []models.MajorIncidentMember{
			{Username: "alice", SlackUserID: "UALICE", Name: "Alice"},
			{Username: "bob", Name: "Bob"},
			{SlackUserID: "UEXT", Name: "Ext Partner"},
		},
	}
	if err := db.CreateMajorIncident(inc, time.Now().Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	return inc
}

func TestChannelName(t *testing.T) {
	inc := &models.MajorIncident{ID: 12, Title: "Server DOWN: ÄÖ api.example.com!"}
	if got := ChannelName(inc); got != "inc-12-server-down-api-example-com" {
		t.Errorf("name = %q", got)
	}
	inc.Title = strings.Repeat("long title ", 20)
	if got := ChannelName(inc); len(got) > 80 || strings.HasSuffix(got, "-") {
		t.Errorf("long name = %q (%d)", got, len(got))
	}
}

func TestChannelLifecycle(t *testing.T) {
	_, f, drain := setup(t)
	inc := openIncident(t, "Shop down")
	f.taken["inc-1-shop-down"] = true

	// Without inviting the team only the lead is invited; bob has no
	// Slack ID.
	IncidentOpened(inc.ID, false)
	drain()
	calls := f.takeCalls()
	if len(calls) != 3 || calls[0] != "create inc-1-shop-down-2" || !strings.HasPrefix(calls[1], "post CINC1SHOPDOWN2 *INC-1: Shop down*") || calls[2] != "invite CINC1SHOPDOWN2 UALICE" {
		t.Fatalf("calls = %q", calls)
	}
	got, _ := db.GetMajorIncident(inc.ID)
	if got.SlackChannelID != "CINC1SHOPDOWN2" {
		t.Errorf("channel = %q", got.SlackChannelID)
	}
	// A second open does nothing.
	IncidentOpened(inc.ID, true)
	drain()
	if calls := f.takeCalls(); len(calls) != 0 {
		t.Errorf("second open calls = %q", calls)
	}

	EventsAdded(inc.ID, []models.MajorIncidentEvent{
		{Kind: "update", Author: "alice", Text: "Restarted"},
		{Kind: "severity", Author: "bob", Text: "Severity changed from critical to warning"},
		{Kind: "slack_message", Author: "alice", Text: "not posted"},
	})
	MembersAdded(inc.ID, []string{"UEXT"})
	Closed(inc.ID, "alice")
	Reopened(inc.ID, "alice")
	drain()
	want := []string{
		"post CINC1SHOPDOWN2 *Alice:* Restarted",
		"post CINC1SHOPDOWN2 _Severity changed from critical to warning · Bob_",
		"invite CINC1SHOPDOWN2 UEXT",
	}
	calls = f.takeCalls()
	if len(calls) != 7 {
		t.Fatalf("calls = %q", calls)
	}
	for i, w := range want {
		if calls[i] != w {
			t.Errorf("call %d = %q, want %q", i, calls[i], w)
		}
	}
	if !strings.HasPrefix(calls[3], "post CINC1SHOPDOWN2 _Incident closed · Alice_") || calls[4] != "archive CINC1SHOPDOWN2" ||
		calls[5] != "unarchive CINC1SHOPDOWN2" || calls[6] != "post CINC1SHOPDOWN2 _Incident reopened · Alice_" {
		t.Errorf("close and reopen calls = %q", calls[3:])
	}
}

func TestMessagesToTimeline(t *testing.T) {
	s, f, drain := setup(t)
	inc := openIncident(t, "Shop down")
	IncidentOpened(inc.ID, true)
	drain()
	ch := "CINC1SHOPDOWN"
	ctx := context.Background()

	slackMessages := func() []models.MajorIncidentEvent {
		events, _ := db.GetMajorIncidentEvents(inc.ID)
		var out []models.MajorIncidentEvent
		for _, e := range events {
			if e.Kind == models.MajorIncidentEventSlackMessage {
				out = append(out, e)
			}
		}
		return out
	}

	s.handleMessage(ctx, MessageEvent{Channel: ch, Message: Message{TS: "1800000100.000100", User: "UALICE", Text: "Looking at <@UEXT> &amp; <https://status.example.com|status>"}})
	s.handleMessage(ctx, MessageEvent{Channel: ch, Message: Message{TS: "1800000101.500100", User: "UEXT", Text: "On it"}})
	// jman's own posts, joins and other channels are skipped.
	s.handleMessage(ctx, MessageEvent{Channel: ch, Message: Message{TS: "1800000102.000100", BotID: "B1", Text: "*Alice:* x"}})
	s.handleMessage(ctx, MessageEvent{Channel: ch, SubType: "channel_join", Message: Message{TS: "1800000103.000100", User: "UALICE", SubType: "channel_join"}})
	s.handleMessage(ctx, MessageEvent{Channel: "COTHER", Message: Message{TS: "1800000104.000100", User: "UALICE", Text: "elsewhere"}})

	msgs := slackMessages()
	if len(msgs) != 2 {
		t.Fatalf("messages = %+v", msgs)
	}
	if msgs[0].Author != "alice" || msgs[0].Text != "Looking at @Ext Partner & status (https://status.example.com)" {
		t.Errorf("first = %q by %q", msgs[0].Text, msgs[0].Author)
	}
	if msgs[1].Author != "Ext Partner" || !msgs[1].OccurredAt.Equal(time.Unix(1800000101, 500000000).UTC()) {
		t.Errorf("second = %+v", msgs[1])
	}

	// Edits and deletions update the entries.
	s.handleMessage(ctx, MessageEvent{Channel: ch, SubType: "message_changed", Changed: &Message{TS: "1800000101.500100", User: "UEXT", Text: "On it now"}})
	s.handleMessage(ctx, MessageEvent{Channel: ch, SubType: "message_deleted", DeletedTS: "1800000100.000100"})
	msgs = slackMessages()
	if msgs[0].Text != "(message deleted in Slack)" || msgs[1].Text != "On it now" {
		t.Errorf("after edit and delete = %q, %q", msgs[0].Text, msgs[1].Text)
	}
	if !strings.Contains(string(msgs[1].Data), `"slack_user_id":"UEXT"`) || !strings.Contains(string(msgs[1].Data), `"edited":true`) {
		t.Errorf("data = %s", msgs[1].Data)
	}

	// Catching up adds what was missed, once.
	f.history[ch] = []Message{
		{TS: "1800000101.500100", User: "UEXT", Text: "On it"},
		{TS: "1800000200.000100", User: "UALICE", Text: "Missed while offline"},
		{TS: "1800000201.000100", BotID: "B1", Text: "jman"},
	}
	s.catchUp(ctx)
	s.catchUp(ctx)
	msgs = slackMessages()
	if len(msgs) != 3 || msgs[2].Text != "Missed while offline" {
		t.Errorf("after catch up = %+v", msgs)
	}
}

func TestFilesInMessages(t *testing.T) {
	s, _, drain := setup(t)
	inc := openIncident(t, "Shop down")
	IncidentOpened(inc.ID, true)
	drain()
	ctx := context.Background()
	ch := "CINC1SHOPDOWN"

	// A pasted screenshot, as Slack sends it.
	raw := `{"type":"message","subtype":"file_share","channel":"` + ch + `","user":"UALICE","text":"","ts":"1800000300.000100",
		"files":[{"id":"F1","name":"image.png","title":"image.png","mimetype":"image/png"}]}`
	var msg slackevents.MessageEvent
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}
	s.handleMessage(ctx, messageEvent(&msg))
	s.handleMessage(ctx, MessageEvent{Channel: ch, SubType: "file_share", Message: Message{
		TS: "1800000301.000100", User: "UALICE", SubType: "file_share", Text: "The log",
		Files: []File{{Name: "error.log", Mimetype: "text/plain"}, {Mimetype: "image/jpeg"}},
	}})
	// Nothing to show at all: not stored.
	s.handleMessage(ctx, MessageEvent{Channel: ch, Message: Message{TS: "1800000302.000100", User: "UALICE"}})

	events, _ := db.GetMajorIncidentEvents(inc.ID)
	var texts []string
	for _, e := range events {
		if e.Kind == models.MajorIncidentEventSlackMessage {
			texts = append(texts, e.Text)
		}
	}
	want := []string{"[image]", "The log [file: error.log] [image]"}
	if strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Errorf("texts = %q, want %q", texts, want)
	}
}

func TestActionEventMessage(t *testing.T) {
	inc := &models.MajorIncident{Members: []models.MajorIncidentMember{{Username: "alice", Name: "Alice"}}}
	e := models.MajorIncidentEvent{Kind: models.MajorIncidentEventAction, Author: "alice",
		Text: "Action item assigned to Pat: Ask the host", Data: json.RawMessage(`{"action_id":3,"mention":"UPAT"}`)}
	if got := eventMessage(inc, e); got != "_Action item assigned to Pat: Ask the host · Alice_ <@UPAT>" {
		t.Errorf("message = %q", got)
	}
	e.Data = json.RawMessage(`{"action_id":3}`)
	if got := eventMessage(inc, e); got != "_Action item assigned to Pat: Ask the host · Alice_" {
		t.Errorf("message without mention = %q", got)
	}
}
