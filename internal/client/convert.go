package client

import (
	"fmt"
	"strings"
	"time"

	"github.com/gotd/td/tg"
)

func unixTime(v int) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(int64(v), 0)
}

func joinName(first, last string) string {
	return strings.TrimSpace(first + " " + last)
}

// peerFromUser converts a user.
func peerFromUser(u *tg.User) Peer {
	p := Peer{
		ID:         User(u.ID),
		AccessHash: u.AccessHash,
		Name:       joinName(u.FirstName, u.LastName),
		Username:   u.Username,
		Self:       u.Self,
		Bot:        u.Bot,
		Deleted:    u.Deleted,
		Contact:    u.Contact,
		Min:        u.Min,
	}
	if p.Username == "" {
		for _, un := range u.Usernames {
			if un.Active {
				p.Username = un.Username
				break
			}
		}
	}
	if s, ok := u.GetStatus(); ok {
		p.Status = statusOf(s)
	}
	if p.Deleted && p.Name == "" {
		p.Name = "Deleted Account"
	}
	return p
}

func statusOf(s tg.UserStatusClass) Status {
	switch s := s.(type) {
	case *tg.UserStatusOnline:
		return Status{Online: true, Expires: unixTime(s.Expires)}
	case *tg.UserStatusOffline:
		return Status{LastSeen: unixTime(s.WasOnline)}
	case *tg.UserStatusRecently:
		return Status{Approx: "recently"}
	case *tg.UserStatusLastWeek:
		return Status{Approx: "within a week"}
	case *tg.UserStatusLastMonth:
		return Status{Approx: "within a month"}
	default:
		return Status{Approx: "long ago"}
	}
}

// peerFromChat converts a basic group or a channel. ok is false for
// chatEmpty.
func peerFromChat(c tg.ChatClass) (p Peer, ok bool) {
	switch c := c.(type) {
	case *tg.Chat:
		return Peer{ID: Chat(c.ID), Name: c.Title}, true
	case *tg.ChatForbidden:
		return Peer{ID: Chat(c.ID), Name: c.Title}, true
	case *tg.Channel:
		p := Peer{
			ID:         Channel(c.ID),
			AccessHash: c.AccessHash,
			Name:       c.Title,
			Username:   c.Username,
			Broadcast:  c.Broadcast,
			Megagroup:  c.Megagroup,
			Forum:      c.Forum,
			Min:        c.Min,
		}
		if p.Username == "" {
			for _, un := range c.Usernames {
				if un.Active {
					p.Username = un.Username
					break
				}
			}
		}
		return p, true
	case *tg.ChannelForbidden:
		return Peer{
			ID:         Channel(c.ID),
			AccessHash: c.AccessHash,
			Name:       c.Title,
			Broadcast:  c.Broadcast,
			Megagroup:  c.Megagroup,
		}, true
	default:
		return Peer{}, false
	}
}

// names looks up display names of peers for service messages and forwards.
type names interface {
	name(id PeerID) string
}

// messageFrom converts a message. ok is false for messageEmpty.
func messageFrom(m tg.MessageClass, n names) (Message, bool) {
	switch m := m.(type) {
	case *tg.Message:
		msg := Message{
			ID:         m.ID,
			Peer:       PeerIDOf(m.PeerID),
			Date:       unixTime(m.Date),
			EditDate:   unixTime(m.EditDate),
			Out:        m.Out,
			Post:       m.Post,
			Mentioned:  m.Mentioned,
			Pinned:     m.Pinned,
			Text:       m.Message,
			Entities:   m.Entities,
			PostAuthor: m.PostAuthor,
			GroupedID:  m.GroupedID,
		}
		if m.FromID != nil {
			msg.From = PeerIDOf(m.FromID)
		}
		msg.ReplyTo, msg.TopicID = replyOf(m.ReplyTo, msg.Peer)
		if r, ok := m.GetReplies(); ok && r.Comments {
			msg.Comments = &Comments{Group: Channel(r.ChannelID), Count: r.Replies, MaxID: r.MaxID, ReadMaxID: r.ReadMaxID}
		}
		if f, ok := m.GetFwdFrom(); ok {
			msg.FwdFrom = forwardName(f, n)
		}
		if m.Media != nil {
			msg.Media = mediaSummary(m.Media)
		}
		if p, ok := m.Media.(*tg.MessageMediaPoll); ok {
			msg.Poll = pollOf(p)
		}
		msg.Reactions = reactionsOf(m.Reactions)
		msg.Buttons, msg.Keyboard = markupOf(m.ReplyMarkup)
		return msg, true
	case *tg.MessageService:
		msg := Message{
			ID:        m.ID,
			Peer:      PeerIDOf(m.PeerID),
			Date:      unixTime(m.Date),
			Out:       m.Out,
			Post:      m.Post,
			Mentioned: m.Mentioned,
		}
		if m.FromID != nil {
			msg.From = PeerIDOf(m.FromID)
		}
		msg.ReplyTo, msg.TopicID = replyOf(m.ReplyTo, msg.Peer)
		if _, ok := m.Action.(*tg.MessageActionTopicCreate); ok {
			// The first message of a topic is in the topic.
			msg.TopicID = m.ID
		}
		actor := "Channel"
		if !msg.From.IsZero() {
			actor = n.name(msg.From)
		} else if !msg.Peer.IsZero() && msg.Peer.Kind == KindUser {
			actor = n.name(msg.Peer)
		}
		msg.Service = serviceText(actor, m.Action, n)
		return msg, true
	default:
		return Message{}, false
	}
}

func forwardName(f tg.MessageFwdHeader, n names) string {
	if f.FromName != "" {
		return f.FromName
	}
	if from, ok := f.GetFromID(); ok {
		return n.name(PeerIDOf(from))
	}
	return "unknown"
}

func durationText(seconds int) string {
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// SizeText formats a size in bytes.
func SizeText(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// mediaSummary describes media in one line, as the dialog list of Telegram
// Desktop does (history/history_item_helpers.cpp, Ui::Text for media).
func mediaSummary(m tg.MessageMediaClass) string {
	switch m := m.(type) {
	case *tg.MessageMediaPhoto:
		if m.TTLSeconds != 0 {
			return "self-destructing photo"
		}
		return "photo"
	case *tg.MessageMediaDocument:
		return documentSummary(m)
	case *tg.MessageMediaGeo, *tg.MessageMediaGeoLive:
		return "location"
	case *tg.MessageMediaVenue:
		return "venue: " + m.Title
	case *tg.MessageMediaContact:
		return "contact: " + joinName(m.FirstName, m.LastName)
	case *tg.MessageMediaPoll:
		return "poll: " + m.Poll.Question.Text
	case *tg.MessageMediaDice:
		return fmt.Sprintf("%s %d", m.Emoticon, m.Value)
	case *tg.MessageMediaGame:
		return "game: " + m.Game.Title
	case *tg.MessageMediaInvoice:
		return "invoice: " + m.Title
	case *tg.MessageMediaStory:
		return "story"
	case *tg.MessageMediaGiveaway, *tg.MessageMediaGiveawayResults:
		return "giveaway"
	case *tg.MessageMediaPaidMedia:
		return "paid media"
	case *tg.MessageMediaWebPage, *tg.MessageMediaEmpty:
		// The link is in the text.
		return ""
	case *tg.MessageMediaUnsupported:
		return "unsupported media"
	default:
		return "media"
	}
}

func documentSummary(m *tg.MessageMediaDocument) string {
	doc, ok := m.Document.(*tg.Document)
	if !ok {
		if m.TTLSeconds != 0 {
			return "self-destructing media"
		}
		return "file"
	}
	var (
		fileName      string
		audio         *tg.DocumentAttributeAudio
		video         *tg.DocumentAttributeVideo
		sticker       *tg.DocumentAttributeSticker
		animated      bool
		customEmojiOK bool
	)
	for _, a := range doc.Attributes {
		switch a := a.(type) {
		case *tg.DocumentAttributeFilename:
			fileName = a.FileName
		case *tg.DocumentAttributeAudio:
			audio = a
		case *tg.DocumentAttributeVideo:
			video = a
		case *tg.DocumentAttributeSticker:
			sticker = a
		case *tg.DocumentAttributeAnimated:
			animated = true
		case *tg.DocumentAttributeCustomEmoji:
			customEmojiOK = true
		}
	}
	switch {
	case sticker != nil:
		return strings.TrimSpace(sticker.Alt + " sticker")
	case customEmojiOK:
		return "emoji"
	case audio != nil && (audio.Voice || m.Voice):
		return "voice " + durationText(audio.Duration)
	case video != nil && (video.RoundMessage || m.Round):
		return "video message " + durationText(int(video.Duration))
	case animated:
		return "GIF"
	case video != nil:
		return "video " + durationText(int(video.Duration))
	case audio != nil:
		title := strings.TrimSpace(strings.Trim(audio.Performer+" – "+audio.Title, " –"))
		if title == "" {
			title = fileName
		}
		return strings.TrimSpace("audio " + title + " " + durationText(audio.Duration))
	default:
		if fileName == "" {
			fileName = "file"
		}
		return fileName + " " + SizeText(doc.Size)
	}
}

// serviceText renders a service message action, after tdesktop's
// history/history_service.cpp (prepareServiceText...).
func serviceText(actor string, a tg.MessageActionClass, n names) string {
	userList := func(ids []int64) string {
		parts := make([]string, 0, len(ids))
		for _, id := range ids {
			parts = append(parts, n.name(User(id)))
		}
		return strings.Join(parts, ", ")
	}
	switch a := a.(type) {
	case *tg.MessageActionChatCreate:
		return fmt.Sprintf("%s created the group «%s»", actor, a.Title)
	case *tg.MessageActionChannelCreate:
		return fmt.Sprintf("Channel «%s» created", a.Title)
	case *tg.MessageActionChatEditTitle:
		return fmt.Sprintf("%s changed the title to «%s»", actor, a.Title)
	case *tg.MessageActionChatEditPhoto:
		return actor + " changed the photo"
	case *tg.MessageActionChatDeletePhoto:
		return actor + " removed the photo"
	case *tg.MessageActionChatAddUser:
		if len(a.Users) == 1 && n.name(User(a.Users[0])) == actor {
			return actor + " joined the group"
		}
		return fmt.Sprintf("%s added %s", actor, userList(a.Users))
	case *tg.MessageActionChatDeleteUser:
		who := n.name(User(a.UserID))
		if who == actor {
			return actor + " left the group"
		}
		return fmt.Sprintf("%s removed %s", actor, who)
	case *tg.MessageActionChatJoinedByLink:
		return actor + " joined the group via invite link"
	case *tg.MessageActionChatJoinedByRequest:
		return actor + " was accepted to the group"
	case *tg.MessageActionChatMigrateTo:
		return "The group was upgraded to a supergroup"
	case *tg.MessageActionChannelMigrateFrom:
		return fmt.Sprintf("Upgraded from the group «%s»", a.Title)
	case *tg.MessageActionPinMessage:
		return actor + " pinned a message"
	case *tg.MessageActionHistoryClear:
		return "History cleared"
	case *tg.MessageActionPhoneCall:
		kind := "call"
		if a.Video {
			kind = "video call"
		}
		switch a.Reason.(type) {
		case *tg.PhoneCallDiscardReasonMissed:
			return "Missed " + kind
		case *tg.PhoneCallDiscardReasonBusy:
			return "Declined " + kind
		}
		if a.Duration > 0 {
			return fmt.Sprintf("%s (%s)", capitalize(kind), durationText(a.Duration))
		}
		return capitalize(kind)
	case *tg.MessageActionScreenshotTaken:
		return actor + " took a screenshot"
	case *tg.MessageActionContactSignUp:
		return actor + " joined Telegram"
	case *tg.MessageActionSetMessagesTTL:
		if a.Period == 0 {
			return actor + " disabled the auto-delete timer"
		}
		return fmt.Sprintf("%s set messages to auto-delete in %s", actor, (time.Duration(a.Period) * time.Second).String())
	case *tg.MessageActionGroupCall:
		if a.Duration > 0 {
			return fmt.Sprintf("Video chat ended (%s)", durationText(a.Duration))
		}
		return actor + " started a video chat"
	case *tg.MessageActionInviteToGroupCall:
		return fmt.Sprintf("%s invited %s to the video chat", actor, userList(a.Users))
	case *tg.MessageActionTopicCreate:
		return fmt.Sprintf("%s created the topic «%s»", actor, a.Title)
	case *tg.MessageActionTopicEdit:
		return actor + " edited the topic"
	case *tg.MessageActionGameScore:
		return fmt.Sprintf("%s scored %d", actor, a.Score)
	case *tg.MessageActionCustomAction:
		return a.Message
	case *tg.MessageActionBotAllowed:
		return "You allowed this bot to message you"
	case *tg.MessageActionSetChatTheme:
		return actor + " changed the chat theme"
	case *tg.MessageActionGiftPremium, *tg.MessageActionGiftCode, *tg.MessageActionStarGift:
		return actor + " sent a gift"
	case *tg.MessageActionBoostApply:
		return actor + " boosted the group"
	default:
		return "Service message"
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// replyOf returns the message a reply header replies to and the thread it
// is in. A message of a forum topic that replies to nothing names only the
// topic, as the reply to the topic's first message. Outside a forum, a
// reply of a channel is in the thread of the message it replies to, which
// starts there unless the header names its top.
func replyOf(r tg.MessageReplyHeaderClass, peer PeerID) (replyTo, topic int) {
	h, ok := r.(*tg.MessageReplyHeader)
	if !ok {
		return 0, 0
	}
	if !h.ForumTopic {
		if peer.Kind != KindChannel {
			return h.ReplyToMsgID, 0
		}
		if h.ReplyToTopID != 0 {
			return h.ReplyToMsgID, h.ReplyToTopID
		}
		return h.ReplyToMsgID, h.ReplyToMsgID
	}
	if h.ReplyToTopID != 0 {
		return h.ReplyToMsgID, h.ReplyToTopID
	}
	return 0, h.ReplyToMsgID
}
