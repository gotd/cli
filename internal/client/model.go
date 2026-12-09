// Package client holds the state of an interactive Telegram client: peers,
// dialogs and loaded history, kept current by RPC results and updates.
//
// State is pure: it does no I/O and is tested with sequences of updates.
// Client wraps it with the RPCs that fill it.
package client

import (
	"strconv"
	"time"

	"github.com/gotd/td/tg"
)

// PeerKind is the kind of a peer.
type PeerKind uint8

// Peer kinds.
const (
	KindUser PeerKind = iota + 1
	KindChat
	KindChannel
)

// PeerID identifies a user, a basic group or a channel.
type PeerID struct {
	Kind PeerKind
	ID   int64
}

// IsZero reports whether the id is unset.
func (p PeerID) IsZero() bool { return p.Kind == 0 }

func (p PeerID) String() string {
	switch p.Kind {
	case KindUser:
		return "user:" + strconv.FormatInt(p.ID, 10)
	case KindChat:
		return "chat:" + strconv.FormatInt(p.ID, 10)
	case KindChannel:
		return "channel:" + strconv.FormatInt(p.ID, 10)
	default:
		return "none"
	}
}

// User, Chat and Channel make a PeerID.
func User(id int64) PeerID    { return PeerID{Kind: KindUser, ID: id} }
func Chat(id int64) PeerID    { return PeerID{Kind: KindChat, ID: id} }
func Channel(id int64) PeerID { return PeerID{Kind: KindChannel, ID: id} }

// PeerIDOf converts a tg.PeerClass.
func PeerIDOf(p tg.PeerClass) PeerID {
	switch p := p.(type) {
	case *tg.PeerUser:
		return User(p.UserID)
	case *tg.PeerChat:
		return Chat(p.ChatID)
	case *tg.PeerChannel:
		return Channel(p.ChannelID)
	default:
		return PeerID{}
	}
}

// Status is the online status of a user.
type Status struct {
	// Online until Expires.
	Online  bool
	Expires time.Time
	// LastSeen is set when the exact time is known.
	LastSeen time.Time
	// Approx is "recently", "within a week", "within a month" or "long ago"
	// when the exact time is hidden.
	Approx string
}

// Peer is a user, a basic group or a channel.
type Peer struct {
	ID         PeerID
	AccessHash int64
	// Name is the display name: first and last name of a user, the title of
	// a group or channel.
	Name     string
	Username string
	Self     bool
	Bot      bool
	Deleted  bool
	// Broadcast is a channel (as opposed to a supergroup).
	Broadcast bool
	Megagroup bool
	Forum     bool
	Contact   bool
	Status    Status
	// Min is set when only a "min" constructor was seen: no usable access hash.
	Min bool
}

// Input returns the input peer, or nil if the access hash is unknown.
func (p *Peer) Input() tg.InputPeerClass {
	if p == nil {
		return nil
	}
	switch p.ID.Kind {
	case KindUser:
		if p.Self {
			return &tg.InputPeerSelf{}
		}
		return &tg.InputPeerUser{UserID: p.ID.ID, AccessHash: p.AccessHash}
	case KindChat:
		return &tg.InputPeerChat{ChatID: p.ID.ID}
	case KindChannel:
		return &tg.InputPeerChannel{ChannelID: p.ID.ID, AccessHash: p.AccessHash}
	default:
		return nil
	}
}

// IsGroup reports whether the peer is a basic group or a supergroup.
func (p *Peer) IsGroup() bool {
	return p.ID.Kind == KindChat || (p.ID.Kind == KindChannel && !p.Broadcast)
}

// Message is a message of a dialog.
type Message struct {
	ID   int
	Peer PeerID
	// From is the author, zero for posts of a channel signed by the channel
	// itself and for incoming messages of private chats (the peer).
	From     PeerID
	Date     time.Time
	EditDate time.Time
	Out      bool
	// Post is a channel post.
	Post      bool
	Mentioned bool
	Pinned    bool
	Text      string
	Entities  []tg.MessageEntityClass
	// ReplyTo is the id of the message this one replies to, 0 if none.
	ReplyTo int
	// TopicID is the thread of a channel message: the forum topic, the id
	// of the topic's first message (0 for General), or outside a forum the
	// first message of the reply thread (0 for none).
	TopicID int
	// Comments is the comment thread of a channel post, nil for none.
	Comments *Comments
	// FwdFrom is the name of the original author of a forwarded message.
	FwdFrom string
	// Media is a short description of the attached media, empty if none.
	Media string
	// Poll is the poll of the message, nil for none.
	Poll *Poll
	// Service is the text of a service message (joined, pinned, …); for
	// those Text is empty.
	Service string
	// PostAuthor is the signature of a channel post.
	PostAuthor string
	GroupedID  int64
	// Reactions are the counts of reactions, in server order.
	Reactions []Reaction
	// Buttons are the inline keyboard of a bot under the message.
	Buttons [][]Button
	// Keyboard is the reply keyboard the message shows, or hides.
	Keyboard *Keyboard
}

// Reaction is the count of one reaction to a message.
type Reaction struct {
	// Emoji is the reaction: an emoji, or a placeholder for custom emoji
	// and paid reactions.
	Emoji string
	Count int
	// Chosen: one of ours.
	Chosen bool
}

// Comments is the comment thread of a channel post, in the channel's
// discussion group.
type Comments struct {
	Group PeerID
	Count int
	// MaxID is the newest comment, ReadMaxID the newest one we read.
	MaxID     int
	ReadMaxID int
}

// Unread reports whether the thread has comments we have not read.
func (c *Comments) Unread() bool { return c.MaxID > c.ReadMaxID }

// GeneralTopic is the id of a forum's General topic, which holds the
// messages of no other topic.
const GeneralTopic = 1

// Topic is a topic of a forum.
type Topic struct {
	// ID is the id of the topic's first message; General is GeneralTopic.
	ID             int
	Title          string
	IconColor      int
	Closed         bool
	TopMessage     int
	ReadInboxMaxID int
	// ReadOutboxMaxID: our messages of the topic up to it are read.
	ReadOutboxMaxID int
	UnreadCount     int
	Top             *Message
}

// TopicKey is the topic a message is in: GeneralTopic when it has none.
func (m *Message) TopicKey() int {
	if m.TopicID == 0 {
		return GeneralTopic
	}
	return m.TopicID
}

// IsService reports whether the message is a service message.
func (m *Message) IsService() bool { return m.Service != "" }

// Draft is the unsent text of a dialog.
type Draft struct {
	Text    string
	ReplyTo int
	Date    time.Time
}

// Dialog is an entry of the dialog list.
type Dialog struct {
	Peer            PeerID
	TopMessage      int
	ReadInboxMaxID  int
	ReadOutboxMaxID int
	UnreadCount     int
	UnreadMentions  int
	UnreadMark      bool
	Pinned          bool
	FolderID        int
	MuteUntil       time.Time
	Draft           Draft
}

// Muted reports whether notifications of the dialog are off at now.
func (d *Dialog) Muted(now time.Time) bool { return d.MuteUntil.After(now) }

// Unread reports whether the dialog has unread messages or the unread mark.
func (d *Dialog) Unread() bool { return d.UnreadCount > 0 || d.UnreadMark }

// ArchiveFolderID is the peer folder of archived chats.
const ArchiveFolderID = 1

// Folder is a dialog filter shown as a tab.
type Folder struct {
	ID    int
	Title string
	// Default is the "All chats" folder, with no rules.
	Default bool
	// Archive is the archived chats, a peer folder rather than a filter.
	Archive bool

	Contacts        bool
	NonContacts     bool
	Groups          bool
	Broadcasts      bool
	Bots            bool
	ExcludeMuted    bool
	ExcludeRead     bool
	ExcludeArchived bool

	Pinned  []PeerID
	Include []PeerID
	Exclude []PeerID
}

// Typing is a user typing in a dialog.
type Typing struct {
	User    PeerID
	Action  string
	Expires time.Time
}

// DialogView is a dialog with what the list shows of it.
type DialogView struct {
	Dialog
	Peer *Peer
	Top  *Message
}
