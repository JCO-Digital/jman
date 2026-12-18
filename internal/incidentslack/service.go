package incidentslack

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/slackemoji"
	"github.com/JCO-Digital/jman/internal/verb"
)

// usersTTL is how long the workspace's user list is cached.
const usersTTL = time.Hour

// jobTimeout bounds one Slack change.
const jobTimeout = 30 * time.Second

// Service posts to and reads from the incident channels. Its changes run
// one at a time, in order, so a channel exists before it's posted to and
// a closing message comes before the archive.
type Service struct {
	api       API
	botUserID string
	teamURL   string
	jobs      chan func(context.Context)

	usersMu  sync.Mutex
	users    []User
	usersAt  time.Time
	userByID map[string]User
}

var current atomic.Pointer[Service]

// get is the running service, nil when Slack channels are off.
func get() *Service { return current.Load() }

// Enabled reports whether incidents get Slack channels.
func Enabled() bool { return get() != nil }

// TeamURL is the workspace's URL, e.g. https://example.slack.com/, or ""
// when Slack channels are off.
func TeamURL() string {
	if s := get(); s != nil {
		return s.teamURL
	}
	return ""
}

// Start connects to Slack when the bot token and the app-level token are
// set: it starts the worker that changes channels, the Socket Mode
// connection that reads their messages and the nag. Without the tokens it does
// nothing, and incidents work without channels.
func Start(ctx context.Context) error {
	if config.Cfg.TokenSlack == "" || config.Cfg.SlackAppToken == "" {
		verb.LogPrintf(verb.Normal, "Incident Slack channels are off (slackToken and slackAppToken are needed)")
		return nil
	}
	s, err := newService(ctx, newSlackAPI(config.Cfg.TokenSlack))
	if err != nil {
		return err
	}
	current.Store(s)
	go s.work(ctx)
	go s.listen(ctx, config.Cfg.TokenSlack, config.Cfg.SlackAppToken)
	go s.nagLoop(ctx)
	return nil
}

func newService(ctx context.Context, api API) (*Service, error) {
	botUserID, teamURL, err := api.AuthTest(ctx)
	if err != nil {
		return nil, fmt.Errorf("slack auth.test: %w", err)
	}
	return &Service{api: api, botUserID: botUserID, teamURL: teamURL, jobs: make(chan func(context.Context), 256)}, nil
}

// work runs the queued changes one by one.
func (s *Service) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.jobs:
			jctx, cancel := context.WithTimeout(ctx, jobTimeout)
			job(jctx)
			cancel()
		}
	}
}

// enqueue queues a change; with the queue full it's dropped and logged.
func (s *Service) enqueue(what string, job func(context.Context)) {
	select {
	case s.jobs <- job:
	default:
		verb.LogPrintf(verb.Normal, "incident Slack: queue full, dropped: %s", what)
	}
}

// --- Users ------------------------------------------------------------------

// Users lists the workspace's people, cached for an hour.
func Users(ctx context.Context) ([]User, error) {
	s := get()
	if s == nil {
		return nil, nil
	}
	return s.cachedUsers(ctx)
}

func (s *Service) cachedUsers(ctx context.Context) ([]User, error) {
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	if s.users != nil && time.Since(s.usersAt) < usersTTL {
		return s.users, nil
	}
	users, err := s.api.Users(ctx)
	if err != nil {
		if s.users != nil {
			return s.users, nil
		}
		return nil, err
	}
	s.users = users
	s.usersAt = time.Now()
	s.userByID = make(map[string]User, len(users))
	for _, u := range users {
		s.userByID[u.ID] = u
	}
	return users, nil
}

// LookupUser returns the workspace member with the ID.
func LookupUser(ctx context.Context, id string) (User, bool) {
	s := get()
	if s == nil {
		return User{}, false
	}
	return s.lookupUser(ctx, id)
}

func (s *Service) lookupUser(ctx context.Context, id string) (User, bool) {
	if _, err := s.cachedUsers(ctx); err != nil {
		return User{}, false
	}
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	u, ok := s.userByID[id]
	return u, ok
}

// --- From jman to Slack -----------------------------------------------------

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// ChannelName is the incident's channel name: inc-<id>-<slug of title>,
// lower case and at most Slack's 80 characters.
func ChannelName(inc *models.MajorIncident) string {
	name := fmt.Sprintf("inc-%d", inc.ID)
	slug := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(inc.Title), "-"), "-")
	if slug != "" {
		name += "-" + slug
	}
	if len(name) > 80 {
		name = strings.TrimRight(name[:80], "-")
	}
	return name
}

// mention is how a message names a person: an @mention with a Slack ID,
// else their name.
func mention(m models.MajorIncidentMember) string {
	if m.SlackUserID != "" {
		return "<@" + m.SlackUserID + ">"
	}
	return m.Name
}

func memberFor(inc *models.MajorIncident, username string) models.MajorIncidentMember {
	for _, m := range inc.Members {
		if m.Username == username {
			return m
		}
	}
	return models.MajorIncidentMember{Username: username, Name: username}
}

func incidentURL(inc *models.MajorIncident) string {
	if base := strings.TrimSuffix(config.Cfg.WebURL, "/"); base != "" {
		return fmt.Sprintf("%s/incidents/%d", base, inc.ID)
	}
	return ""
}

// summary is the message a new channel starts with.
func summary(inc *models.MajorIncident) string {
	var b strings.Builder
	fmt.Fprintf(&b, "*%s: %s*\nSeverity: %s · lead: %s", inc.Ref(), inc.Title, inc.Severity, mention(memberFor(inc, inc.Lead)))
	if inc.Description != "" {
		fmt.Fprintf(&b, "\n\n%s", inc.Description)
	}
	if inc.Impact != "" {
		fmt.Fprintf(&b, "\n\n*Impact:* %s", inc.Impact)
	}
	if u := incidentURL(inc); u != "" {
		fmt.Fprintf(&b, "\n\n<%s|Open in jman>", u)
	}
	b.WriteString("\n\nMessages here go to the incident's timeline in jman.")
	return b.String()
}

// IncidentOpened creates the incident's channel, posts its summary and
// invites the lead, and the rest of the team with inviteTeam.
func IncidentOpened(incidentID int64, inviteTeam bool) {
	if s := get(); s != nil {
		s.enqueue(fmt.Sprintf("channel for INC-%d", incidentID), func(ctx context.Context) {
			if err := s.createChannel(ctx, incidentID, inviteTeam); err != nil {
				verb.LogPrintf(verb.Normal, "incident Slack: channel for INC-%d: %v", incidentID, err)
			}
		})
	}
}

// CreateChannel creates the channel of an incident that has none, as
// IncidentOpened does, and waits for it.
func CreateChannel(ctx context.Context, incidentID int64, inviteTeam bool) error {
	s := get()
	if s == nil {
		return fmt.Errorf("Slack channels are off")
	}
	done := make(chan error, 1)
	s.enqueue(fmt.Sprintf("channel for INC-%d", incidentID), func(ctx context.Context) {
		done <- s.createChannel(ctx, incidentID, inviteTeam)
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) createChannel(ctx context.Context, incidentID int64, inviteTeam bool) error {
	inc, err := db.GetMajorIncident(incidentID)
	if err != nil || inc == nil {
		return fmt.Errorf("load: %v", err)
	}
	if inc.SlackChannelID != "" {
		return nil
	}
	base := ChannelName(inc)
	var channelID string
	for i := 1; i <= 5; i++ {
		name := base
		if i > 1 {
			suffix := fmt.Sprintf("-%d", i)
			name = strings.TrimRight(base[:min(len(base), 80-len(suffix))], "-") + suffix
		}
		channelID, err = s.api.CreatePrivateChannel(ctx, name)
		if err != ErrNameTaken {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	if err := db.SetMajorIncidentSlackChannel(inc.ID, channelID); err != nil {
		return fmt.Errorf("store channel %s: %w", channelID, err)
	}
	inc.SlackChannelID = channelID
	if _, err := s.api.Post(ctx, channelID, summary(inc)); err != nil {
		verb.LogPrintf(verb.Normal, "incident Slack: summary for %s: %v", inc.Ref(), err)
	}
	for _, m := range inc.Members {
		if m.SlackUserID == "" || (!inviteTeam && m.Username != inc.Lead) {
			continue
		}
		if err := s.api.Invite(ctx, channelID, m.SlackUserID); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: invite %s to %s: %v", m.Name, inc.Ref(), err)
		}
	}
	return nil
}

// eventMessage is how a timeline entry is posted to the channel; "" for
// entries that aren't.
func eventMessage(inc *models.MajorIncident, e models.MajorIncidentEvent) string {
	who := memberFor(inc, e.Author).Name
	switch e.Kind {
	case models.MajorIncidentEventUpdate:
		return fmt.Sprintf("*%s:* %s", who, e.Text)
	case models.MajorIncidentEventAIDraft:
		return fmt.Sprintf("📝 *Status summary* · drafted with AI, reviewed by %s\n%s", who, e.Text)
	case models.MajorIncidentEventSlackMessage, models.MajorIncidentEventNag:
		return ""
	case models.MajorIncidentEventAction:
		msg := fmt.Sprintf("_%s · %s_", e.Text, who)
		var d struct {
			Mention string `json:"mention"`
		}
		if json.Unmarshal(e.Data, &d) == nil && d.Mention != "" {
			msg += fmt.Sprintf(" <@%s>", d.Mention)
		}
		return msg
	default:
		return fmt.Sprintf("_%s · %s_", e.Text, who)
	}
}

// EventsAdded posts the incident's new timeline entries to its channel.
func EventsAdded(incidentID int64, events []models.MajorIncidentEvent) {
	s := get()
	if s == nil || len(events) == 0 {
		return
	}
	s.enqueue(fmt.Sprintf("post to INC-%d", incidentID), func(ctx context.Context) {
		inc, err := db.GetMajorIncident(incidentID)
		if err != nil || inc == nil || inc.SlackChannelID == "" {
			return
		}
		for _, e := range events {
			if msg := eventMessage(inc, e); msg != "" {
				if _, err := s.api.Post(ctx, inc.SlackChannelID, msg); err != nil {
					verb.LogPrintf(verb.Normal, "incident Slack: post to %s: %v", inc.Ref(), err)
				}
			}
		}
	})
}

// MembersAdded invites people added to the team to the channel.
func MembersAdded(incidentID int64, slackUserIDs []string) {
	s := get()
	if s == nil || len(slackUserIDs) == 0 {
		return
	}
	s.enqueue(fmt.Sprintf("invite to INC-%d", incidentID), func(ctx context.Context) {
		inc, err := db.GetMajorIncident(incidentID)
		if err != nil || inc == nil || inc.SlackChannelID == "" {
			return
		}
		for _, id := range slackUserIDs {
			if err := s.api.Invite(ctx, inc.SlackChannelID, id); err != nil {
				verb.LogPrintf(verb.Normal, "incident Slack: invite %s to %s: %v", id, inc.Ref(), err)
			}
		}
	})
}

// Closed posts that the incident was closed, with a link to its report,
// and archives its channel.
func Closed(incidentID int64, by string) {
	s := get()
	if s == nil {
		return
	}
	s.enqueue(fmt.Sprintf("archive INC-%d", incidentID), func(ctx context.Context) {
		inc, err := db.GetMajorIncident(incidentID)
		if err != nil || inc == nil || inc.SlackChannelID == "" {
			return
		}
		msg := fmt.Sprintf("_Incident closed · %s_", memberFor(inc, by).Name)
		if u := incidentURL(inc); u != "" {
			msg += fmt.Sprintf("\n<%s/report|The report>", u)
		}
		msg += "\nThis channel is archived now; reopening the incident in jman brings it back."
		if _, err := s.api.Post(ctx, inc.SlackChannelID, msg); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: post to %s: %v", inc.Ref(), err)
		}
		if err := s.api.Archive(ctx, inc.SlackChannelID); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: archive %s: %v", inc.Ref(), err)
		}
	})
}

// Reopened unarchives the incident's channel and posts that it was
// reopened.
func Reopened(incidentID int64, by string) {
	s := get()
	if s == nil {
		return
	}
	s.enqueue(fmt.Sprintf("unarchive INC-%d", incidentID), func(ctx context.Context) {
		inc, err := db.GetMajorIncident(incidentID)
		if err != nil || inc == nil || inc.SlackChannelID == "" {
			return
		}
		if err := s.api.Unarchive(ctx, inc.SlackChannelID); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: unarchive %s: %v", inc.Ref(), err)
			return
		}
		msg := fmt.Sprintf("_Incident reopened · %s_", memberFor(inc, by).Name)
		if _, err := s.api.Post(ctx, inc.SlackChannelID, msg); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: post to %s: %v", inc.Ref(), err)
		}
	})
}

// --- From Slack to jman -----------------------------------------------------

// slackTime parses a Slack ts ("1700000000.123456"), to the millisecond.
func slackTime(ts string) time.Time {
	secStr, fracStr, _ := strings.Cut(ts, ".")
	sec, err := strconv.ParseInt(secStr, 10, 64)
	if err != nil {
		return time.Now().UTC()
	}
	fracStr = (fracStr + "000000")[:6]
	usec, _ := strconv.ParseInt(fracStr, 10, 64)
	return time.Unix(sec, usec*1000).UTC().Truncate(time.Millisecond)
}

var mentionRe = regexp.MustCompile(`<@([A-Z0-9]+)(\|[^>]*)?>`)
var linkRe = regexp.MustCompile(`<((?:https?|mailto):[^|>]+)(?:\|([^>]*))?>`)

// plainText turns Slack's markup into the timeline's text: @mentions by
// name, links as their text and URL, and Slack's escapes undone.
func (s *Service) plainText(ctx context.Context, text string) string {
	text = mentionRe.ReplaceAllStringFunc(text, func(m string) string {
		id := mentionRe.FindStringSubmatch(m)[1]
		if u, ok := s.lookupUser(ctx, id); ok {
			return "@" + u.DisplayName()
		}
		return m
	})
	text = linkRe.ReplaceAllStringFunc(text, func(m string) string {
		p := linkRe.FindStringSubmatch(m)
		if p[2] != "" && p[2] != p[1] {
			return fmt.Sprintf("%s (%s)", p[2], p[1])
		}
		return p[1]
	})
	text = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(text)
	return slackemoji.Replace(text)
}

// messageText is a message's text for the timeline: the text made plain,
// then a label for each file shared with it, "[image]" or "[file: name]".
func (s *Service) messageText(ctx context.Context, m Message) string {
	parts := []string{}
	if t := strings.TrimSpace(s.plainText(ctx, m.Text)); t != "" {
		parts = append(parts, t)
	}
	for _, f := range m.Files {
		switch {
		case strings.HasPrefix(f.Mimetype, "image/"):
			parts = append(parts, "[image]")
		case f.Name != "":
			parts = append(parts, "[file: "+f.Name+"]")
		default:
			parts = append(parts, "[file]")
		}
	}
	return strings.Join(parts, " ")
}

// author is how a Slack user is recorded: the jman username of a team
// member with that Slack ID, else their Slack name.
func (s *Service) author(ctx context.Context, inc *models.MajorIncident, slackUserID string) string {
	for _, m := range inc.Members {
		if m.SlackUserID == slackUserID {
			if m.Username != "" {
				return m.Username
			}
			if m.Name != "" {
				return m.Name
			}
		}
	}
	if u, ok := s.lookupUser(ctx, slackUserID); ok {
		return u.DisplayName()
	}
	return slackUserID
}

// newMessageSubtypes are the subtypes of messages people wrote; the others
// are joins, topic changes and the like.
var newMessageSubtypes = map[string]bool{"": true, "thread_broadcast": true, "file_share": true, "me_message": true}

// addMessage stores a message people wrote in the channel.
func (s *Service) addMessage(ctx context.Context, inc *models.MajorIncident, m Message) {
	if m.BotID != "" || m.User == "" || m.User == s.botUserID || !newMessageSubtypes[m.SubType] {
		return
	}
	text := s.messageText(ctx, m)
	if text == "" {
		return
	}
	data, _ := json.Marshal(map[string]string{"slack_user_id": m.User})
	e := &models.MajorIncidentEvent{
		IncidentID: inc.ID,
		OccurredAt: slackTime(m.TS),
		RecordedAt: time.Now().UTC(),
		Author:     s.author(ctx, inc, m.User),
		Text:       text,
		SlackTS:    m.TS,
		Data:       data,
	}
	if _, err := db.AddSlackMessageEvent(e); err != nil {
		verb.LogPrintf(verb.Normal, "incident Slack: store message in %s: %v", inc.Ref(), err)
	}
}

// MessageEvent is the part of a Slack message event the channels use.
type MessageEvent struct {
	Channel string
	SubType string
	// New messages.
	Message
	// message_changed: the message as it is now.
	Changed *Message
	// message_deleted: the deleted message's ts.
	DeletedTS string
}

// handleMessage brings a message event from an incident channel to the
// timeline: new messages are added, edits and deletions update them.
func (s *Service) handleMessage(ctx context.Context, ev MessageEvent) {
	inc, err := db.GetMajorIncidentBySlackChannel(ev.Channel)
	if err != nil || inc == nil {
		return
	}
	switch ev.SubType {
	case "message_changed":
		if ev.Changed == nil || ev.Changed.BotID != "" {
			return
		}
		if _, err := db.UpdateSlackMessageEvent(inc.ID, ev.Changed.TS, s.messageText(ctx, *ev.Changed), false); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: edit in %s: %v", inc.Ref(), err)
		}
	case "message_deleted":
		if _, err := db.UpdateSlackMessageEvent(inc.ID, ev.DeletedTS, "(message deleted in Slack)", true); err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: deletion in %s: %v", inc.Ref(), err)
		}
	default:
		s.addMessage(ctx, inc, ev.Message)
	}
}

// catchUp reads each open incident channel's messages since the newest
// one stored, for those sent while jman-api wasn't connected. Replies in
// threads aren't in a channel's history; those come only as events.
func (s *Service) catchUp(ctx context.Context) {
	incs, err := db.ListMajorIncidentsWithSlackChannel()
	if err != nil {
		verb.LogPrintf(verb.Normal, "incident Slack: catch up: %v", err)
		return
	}
	for i := range incs {
		inc := &incs[i]
		oldest, err := db.NewestSlackTS(inc.ID)
		if err != nil {
			continue
		}
		msgs, err := s.api.History(ctx, inc.SlackChannelID, oldest)
		if err != nil {
			verb.LogPrintf(verb.Normal, "incident Slack: history of %s: %v", inc.Ref(), err)
			continue
		}
		for _, m := range msgs {
			if m.TS != oldest {
				s.addMessage(ctx, inc, m)
			}
		}
	}
}
