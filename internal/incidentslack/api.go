// Package incidentslack gives each incident (major incident) its own
// private Slack channel: it creates, invites to and archives the channels,
// posts what happens in jman to them, and over Socket Mode brings their
// messages to the incident's timeline. See docs/incidents.md.
package incidentslack

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/slack-go/slack"
)

// Message is a message read from a channel's history.
type Message struct {
	TS      string
	User    string
	BotID   string
	SubType string
	Text    string
	Files   []File
}

// File is a file shared in a message; the timeline shows only that it
// was there.
type File struct {
	Name     string
	Mimetype string
}

// files takes what the timeline uses from a message's files.
func files(fs []slack.File) []File {
	var out []File
	for _, f := range fs {
		name := f.Title
		if name == "" {
			name = f.Name
		}
		out = append(out, File{Name: name, Mimetype: f.Mimetype})
	}
	return out
}

// User is a Slack workspace member.
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RealName string `json:"real_name"`
}

// DisplayName is how jman shows the user.
func (u User) DisplayName() string {
	if u.RealName != "" {
		return u.RealName
	}
	return u.Name
}

// API is the part of Slack's Web API the incident channels use; tests
// replace it.
type API interface {
	// AuthTest returns the bot's user ID and the workspace's URL.
	AuthTest(ctx context.Context) (botUserID, teamURL string, err error)
	// CreatePrivateChannel creates the channel and returns its ID; a name
	// that is taken is ErrNameTaken.
	CreatePrivateChannel(ctx context.Context, name string) (string, error)
	// Invite invites one user; one who is already in it is no error.
	Invite(ctx context.Context, channelID, userID string) error
	Archive(ctx context.Context, channelID string) error
	Unarchive(ctx context.Context, channelID string) error
	// Post posts text and returns the message's ts.
	Post(ctx context.Context, channelID, text string) (string, error)
	// History returns the channel's messages after oldest ("" for all),
	// oldest first.
	History(ctx context.Context, channelID, oldest string) ([]Message, error)
	// OpenDM opens a direct message channel with the user.
	OpenDM(ctx context.Context, userID string) (string, error)
	// Users lists the workspace's people: no bots, no deactivated users.
	Users(ctx context.Context) ([]User, error)
}

// ErrNameTaken is returned for a channel name that is in use.
var ErrNameTaken = errors.New("channel name taken")

// slackAPI is API on slack-go.
type slackAPI struct {
	c *slack.Client
}

func newSlackAPI(token string) *slackAPI {
	return &slackAPI{c: slack.New(token)}
}

func (a *slackAPI) AuthTest(ctx context.Context) (string, string, error) {
	res, err := a.c.AuthTestContext(ctx)
	if err != nil {
		return "", "", err
	}
	return res.UserID, res.URL, nil
}

// slackErr is the Slack API error code in err, if it is one.
func slackErr(err error) string {
	var se slack.SlackErrorResponse
	if errors.As(err, &se) {
		return se.Err
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func (a *slackAPI) CreatePrivateChannel(ctx context.Context, name string) (string, error) {
	ch, err := a.c.CreateConversationContext(ctx, slack.CreateConversationParams{ChannelName: name, IsPrivate: true})
	if err != nil {
		if slackErr(err) == "name_taken" {
			return "", ErrNameTaken
		}
		return "", err
	}
	return ch.ID, nil
}

func (a *slackAPI) Invite(ctx context.Context, channelID, userID string) error {
	_, err := a.c.InviteUsersToConversationContext(ctx, channelID, userID)
	switch slackErr(err) {
	case "", "already_in_channel", "cant_invite_self":
		return nil
	}
	return err
}

func (a *slackAPI) Archive(ctx context.Context, channelID string) error {
	err := a.c.ArchiveConversationContext(ctx, channelID)
	if slackErr(err) == "already_archived" {
		return nil
	}
	return err
}

func (a *slackAPI) Unarchive(ctx context.Context, channelID string) error {
	err := a.c.UnArchiveConversationContext(ctx, channelID)
	if slackErr(err) == "not_archived" {
		return nil
	}
	return err
}

func (a *slackAPI) Post(ctx context.Context, channelID, text string) (string, error) {
	_, ts, err := a.c.PostMessageContext(ctx, channelID, slack.MsgOptionText(text, false))
	return ts, err
}

func (a *slackAPI) History(ctx context.Context, channelID, oldest string) ([]Message, error) {
	var out []Message
	cursor := ""
	for {
		res, err := a.c.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{
			ChannelID: channelID, Oldest: oldest, Cursor: cursor, Limit: 200,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range res.Messages {
			out = append(out, Message{TS: m.Timestamp, User: m.User, BotID: m.BotID, SubType: m.SubType, Text: m.Text, Files: files(m.Files)})
		}
		if !res.HasMore || res.ResponseMetaData.NextCursor == "" {
			break
		}
		cursor = res.ResponseMetaData.NextCursor
	}
	// Slack returns the newest first.
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, nil
}

func (a *slackAPI) OpenDM(ctx context.Context, userID string) (string, error) {
	ch, _, _, err := a.c.OpenConversationContext(ctx, &slack.OpenConversationParameters{Users: []string{userID}})
	if err != nil {
		return "", err
	}
	return ch.ID, nil
}

func (a *slackAPI) Users(ctx context.Context) ([]User, error) {
	users, err := a.c.GetUsersContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("users.list: %w", err)
	}
	var out []User
	for _, u := range users {
		if u.Deleted || u.IsBot || u.ID == "USLACKBOT" {
			continue
		}
		out = append(out, User{ID: u.ID, Name: u.Name, RealName: u.RealName})
	}
	return out, nil
}
