package incidentslack

import (
	"context"
	"time"

	"github.com/JCO-Digital/jman/internal/verb"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"
)

// listen keeps a Socket Mode connection to Slack and handles its events
// until ctx ends. Every (re)connect catches up on the channels' history.
func (s *Service) listen(ctx context.Context, botToken, appToken string) {
	client := socketmode.New(slack.New(botToken, slack.OptionAppLevelToken(appToken)))

	go func() {
		for {
			err := client.RunContext(ctx)
			if ctx.Err() != nil {
				return
			}
			verb.LogPrintf(verb.Normal, "incident Slack: Socket Mode stopped: %v; reconnecting in 30s", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-client.Events:
			if !ok {
				return
			}
			s.handleSocketEvent(ctx, client, evt)
		}
	}
}

func (s *Service) handleSocketEvent(ctx context.Context, client *socketmode.Client, evt socketmode.Event) {
	switch evt.Type {
	case socketmode.EventTypeConnected:
		verb.LogPrintf(verb.Normal, "incident Slack: connected in Socket Mode")
		go s.catchUp(ctx)
	case socketmode.EventTypeInvalidAuth:
		verb.LogPrintf(verb.Normal, "incident Slack: Socket Mode refused slackAppToken")
	case socketmode.EventTypeEventsAPI:
		if evt.Request != nil {
			client.Ack(*evt.Request)
		}
		api, ok := evt.Data.(slackevents.EventsAPIEvent)
		if !ok || api.Type != slackevents.CallbackEvent {
			return
		}
		msg, ok := api.InnerEvent.Data.(*slackevents.MessageEvent)
		if !ok {
			return
		}
		s.handleMessage(ctx, messageEvent(msg))
	}
}

// messageEvent takes what the channels use from a Slack message event.
func messageEvent(m *slackevents.MessageEvent) MessageEvent {
	ev := MessageEvent{
		Channel: m.Channel,
		SubType: m.SubType,
		Message: Message{TS: m.TimeStamp, User: m.User, BotID: m.BotID, SubType: m.SubType, Text: m.Text},
	}
	if m.Message != nil {
		ev.Message.Files = files(m.Message.Files)
	}
	switch m.SubType {
	case "message_changed":
		if m.Message != nil {
			ev.Changed = &Message{TS: m.Message.Timestamp, User: m.Message.User, BotID: m.Message.BotID, Text: m.Message.Text, Files: files(m.Message.Files)}
		}
	case "message_deleted":
		ev.DeletedTS = m.DeletedTimeStamp
		if ev.DeletedTS == "" && m.PreviousMessage != nil {
			ev.DeletedTS = m.PreviousMessage.Timestamp
		}
	}
	return ev
}
