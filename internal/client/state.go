package client

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/gotd/td/tg"
)

// Titles of the folders that are not filters.
const (
	allChats     = "All"
	archiveTitle = "Archive"
)

// typingTimeout is how long a typing action lasts without a repeat, as in
// tdesktop (data/data_session.cpp, kTypingTimeout... 6 seconds).
const typingTimeout = 6 * time.Second

// History is the loaded part of a dialog's history: a contiguous range of
// messages, sorted by id.
type History struct {
	Messages []Message
	// AtStart: the oldest loaded message is the first of the dialog.
	AtStart bool
	// AtEnd: the newest loaded message is the last of the dialog, so new
	// messages are appended.
	AtEnd bool
}

// HistoryMode says how loaded messages join the loaded range.
type HistoryMode uint8

// History modes.
const (
	// Older messages, before the loaded range.
	Older HistoryMode = iota
	// Newer messages, after the loaded range.
	Newer
	// Around replaces the loaded range (a jump to a message, or the first
	// load).
	Around
)

// Changes tells what an operation changed, for the UI to redraw, and what
// the client must fetch to repair the state.
type Changes struct {
	Dialogs bool
	Folders bool
	Typing  bool
	// History of these dialogs changed.
	History []PeerID
	// Refresh: these dialogs must be fetched again (unknown dialog, deleted
	// top message, unread count to recount).
	Refresh []PeerID
	// RefetchFolders: the folder list changed on the server.
	RefetchFolders bool
	// Pins: pinned messages of these dialogs changed.
	Pins []PeerID
	// RefetchPins: these dialogs have pinned messages we don't have.
	RefetchPins []PeerID
}

// Empty reports whether nothing changed.
func (c Changes) Empty() bool {
	return !c.Dialogs && !c.Folders && !c.Typing && len(c.History) == 0 &&
		len(c.Refresh) == 0 && !c.RefetchFolders && len(c.Pins) == 0 && len(c.RefetchPins) == 0
}

// Merge adds other to c.
func (c *Changes) Merge(other Changes) {
	c.Dialogs = c.Dialogs || other.Dialogs
	c.Folders = c.Folders || other.Folders
	c.Typing = c.Typing || other.Typing
	c.RefetchFolders = c.RefetchFolders || other.RefetchFolders
	for _, p := range other.History {
		c.history(p)
	}
	for _, p := range other.Refresh {
		c.refresh(p)
	}
	for _, p := range other.Pins {
		c.pins(p)
	}
	for _, p := range other.RefetchPins {
		c.refetchPins(p)
	}
}

func (c *Changes) pins(p PeerID) {
	if !slices.Contains(c.Pins, p) {
		c.Pins = append(c.Pins, p)
	}
}

func (c *Changes) refetchPins(p PeerID) {
	if !slices.Contains(c.RefetchPins, p) {
		c.RefetchPins = append(c.RefetchPins, p)
	}
}

// HasPins reports whether the pinned messages of p changed.
func (c Changes) HasPins(p PeerID) bool { return slices.Contains(c.Pins, p) }

func (c *Changes) history(p PeerID) {
	if !slices.Contains(c.History, p) {
		c.History = append(c.History, p)
	}
}

func (c *Changes) refresh(p PeerID) {
	if !slices.Contains(c.Refresh, p) {
		c.Refresh = append(c.Refresh, p)
	}
}

// HasHistory reports whether the history of p changed.
func (c Changes) HasHistory(p PeerID) bool { return slices.Contains(c.History, p) }

type dialogState struct {
	Dialog
	top *Message
	// pinnedOrder sorts pinned dialogs, lower first.
	pinnedOrder int
}

// State is the client's model. It is safe for concurrent use.
type State struct {
	mu        sync.Mutex
	self      PeerID
	peers     map[PeerID]*Peer
	dialogs   map[PeerID]*dialogState
	histories map[PeerID]*History
	// threads are the loaded histories of forum topics.
	threads map[threadKey]*History
	// topics are the loaded topics of forums.
	topics map[PeerID][]Topic
	// index maps ids of messages of private chats and basic groups, which
	// share one sequence per account, to their dialog: updateDeleteMessages
	// has no peer (tdesktop Data::Session::processMessagesDeleted).
	index  map[int]PeerID
	typing map[PeerID][]Typing
	pins   map[PeerID]*pinsState
	// bots: commands of bots, from users.getFullUser.
	bots map[PeerID]BotInfo
	// usedKeyboard: the newest message whose single-use reply keyboard
	// was used.
	usedKeyboard map[PeerID]int
	folders      []Folder
	// allDialogs: the whole dialog list is loaded.
	allDialogs bool
}

// NewState creates an empty state.
func NewState() *State {
	return &State{
		peers:     map[PeerID]*Peer{},
		dialogs:   map[PeerID]*dialogState{},
		histories: map[PeerID]*History{},
		threads:   map[threadKey]*History{},
		topics:    map[PeerID][]Topic{},
		index:     map[int]PeerID{},
		typing:    map[PeerID][]Typing{},
		pins:      map[PeerID]*pinsState{},

		bots:         map[PeerID]BotInfo{},
		usedKeyboard: map[PeerID]int{},
	}
}

// SetSelf sets the account's user.
func (s *State) SetSelf(u *tg.User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.self = User(u.ID)
	u.Self = true
	s.applyUser(u)
}

// Self returns the account's user id.
func (s *State) Self() PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.self
}

func (s *State) name(id PeerID) string {
	if id == s.self && !id.IsZero() {
		return "You"
	}
	if p, ok := s.peers[id]; ok && p.Name != "" {
		return p.Name
	}
	return id.String()
}

// Name returns the display name of a peer.
func (s *State) Name(id PeerID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name(id)
}

func (s *State) applyUser(u *tg.User) {
	p := peerFromUser(u)
	if old, ok := s.peers[p.ID]; ok && p.Min {
		// A min constructor has no usable access hash and may lack fields.
		old.Name = p.Name
		if p.Username != "" {
			old.Username = p.Username
		}
		return
	}
	if p.ID == s.self {
		p.Self = true
	}
	if old, ok := s.peers[p.ID]; ok && u.Status == nil {
		// No status field: keep the known one.
		p.Status = old.Status
	}
	s.peers[p.ID] = &p
}

func (s *State) applyChat(c tg.ChatClass) {
	p, ok := peerFromChat(c)
	if !ok {
		return
	}
	if old, ok := s.peers[p.ID]; ok && p.Min {
		old.Name = p.Name
		return
	}
	s.peers[p.ID] = &p
}

// ApplyEntities stores users and chats.
func (s *State) ApplyEntities(users []tg.UserClass, chats []tg.ChatClass) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(users, chats)
}

func (s *State) applyEntities(users []tg.UserClass, chats []tg.ChatClass) {
	for _, u := range users {
		if u, ok := u.(*tg.User); ok {
			s.applyUser(u)
		}
	}
	for _, c := range chats {
		s.applyChat(c)
	}
}

// Peer returns a copy of a peer, false if unknown.
func (s *State) Peer(id PeerID) (Peer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.peers[id]
	if !ok {
		return Peer{}, false
	}
	return *p, true
}

func draftOf(d tg.DraftMessageClass) Draft {
	dm, ok := d.(*tg.DraftMessage)
	if !ok {
		return Draft{}
	}
	draft := Draft{Text: dm.Message, Date: unixTime(dm.Date)}
	if r, ok := dm.ReplyTo.(*tg.InputReplyToMessage); ok {
		draft.ReplyTo = r.ReplyToMsgID
	}
	return draft
}

func (s *State) convert(m tg.MessageClass) (Message, bool) {
	msg, ok := messageFrom(m, s)
	if !ok {
		return msg, false
	}
	// Messages of private chats are addressed to us: the dialog is the
	// sender.
	if msg.Peer.Kind == KindUser && msg.Peer == s.self && !msg.From.IsZero() && msg.From != s.self {
		msg.Peer = msg.From
	}
	return msg, true
}

func (s *State) indexMessage(m *Message) {
	if m.Peer.Kind != KindChannel {
		s.index[m.ID] = m.Peer
	}
}

// ApplyDialogs stores a page of messages.getDialogs or
// messages.getPeerDialogs. pinnedBase orders the pinned dialogs of the page
// after those of earlier pages. all marks the end of the list.
func (s *State) ApplyDialogs(
	dialogs []tg.DialogClass,
	messages []tg.MessageClass,
	users []tg.UserClass,
	chats []tg.ChatClass,
	all bool,
) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(users, chats)

	tops := map[PeerID]Message{}
	for _, m := range messages {
		msg, ok := s.convert(m)
		if !ok {
			continue
		}
		s.indexMessage(&msg)
		tops[msg.Peer] = msg
	}
	pinned := 0
	for _, ds := range s.dialogs {
		if ds.Pinned && ds.pinnedOrder >= pinned {
			pinned = ds.pinnedOrder + 1
		}
	}
	var c Changes
	for _, d := range dialogs {
		d, ok := d.(*tg.Dialog)
		if !ok {
			continue
		}
		id := PeerIDOf(d.Peer)
		ds := &dialogState{Dialog: Dialog{
			Peer:            id,
			TopMessage:      d.TopMessage,
			ReadInboxMaxID:  d.ReadInboxMaxID,
			ReadOutboxMaxID: d.ReadOutboxMaxID,
			UnreadCount:     d.UnreadCount,
			UnreadMentions:  d.UnreadMentionsCount,
			UnreadMark:      d.UnreadMark,
			Pinned:          d.Pinned,
			FolderID:        d.FolderID,
			MuteUntil:       unixTime(d.NotifySettings.MuteUntil),
		}}
		if draft, ok := d.GetDraft(); ok {
			ds.Draft = draftOf(draft)
		}
		if old, ok := s.dialogs[id]; ok && old.Pinned && d.Pinned {
			ds.pinnedOrder = old.pinnedOrder
		} else if d.Pinned {
			ds.pinnedOrder = pinned
			pinned++
		}
		if top, ok := tops[id]; ok && top.ID == d.TopMessage {
			ds.top = &top
		}
		s.dialogs[id] = ds
		if h, ok := s.histories[id]; ok && h.AtEnd && ds.top != nil {
			if n := len(h.Messages); n == 0 || h.Messages[n-1].ID < ds.top.ID {
				// Messages were missed: the loaded range is no longer
				// contiguous with the end.
				h.AtEnd = false
				c.history(id)
			}
		}
	}
	if all {
		s.allDialogs = true
	}
	c.Dialogs = true
	return c
}

// AllDialogs reports whether the whole dialog list is loaded.
func (s *State) AllDialogs() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allDialogs
}

// ApplyHistory stores messages of a dialog loaded with the given mode.
// atStart and atEnd say whether the page reached the first or the last
// message of the dialog.
func (s *State) ApplyHistory(
	peer PeerID,
	messages []tg.MessageClass,
	users []tg.UserClass,
	chats []tg.ChatClass,
	mode HistoryMode,
	atStart, atEnd bool,
) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(users, chats)

	loaded := make([]Message, 0, len(messages))
	for _, m := range messages {
		msg, ok := s.convert(m)
		if !ok || msg.Peer != peer {
			continue
		}
		s.indexMessage(&msg)
		loaded = append(loaded, msg)
	}
	h, ok := s.histories[peer]
	if !ok || mode == Around {
		h = &History{}
		s.histories[peer] = h
		h.Messages = mergeMessages(nil, loaded)
		h.AtStart = atStart
		h.AtEnd = atEnd
	} else {
		h.Messages = mergeMessages(h.Messages, loaded)
		switch mode {
		case Older:
			h.AtStart = h.AtStart || atStart
		case Newer:
			h.AtEnd = h.AtEnd || atEnd
		}
	}
	// The newest message is the top message of the dialog.
	if ds, ok := s.dialogs[peer]; ok && h.AtEnd && len(h.Messages) > 0 {
		last := h.Messages[len(h.Messages)-1]
		if last.ID >= ds.TopMessage {
			ds.TopMessage = last.ID
			ds.top = &last
		}
	}
	var c Changes
	c.history(peer)
	c.Dialogs = true
	return c
}

// mergeMessages merges two lists sorted by id, the second winning on equal
// ids.
func mergeMessages(a, b []Message) []Message {
	byID := make(map[int]Message, len(a)+len(b))
	for _, m := range a {
		byID[m.ID] = m
	}
	for _, m := range b {
		byID[m.ID] = m
	}
	out := make([]Message, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// History returns a copy of the loaded history of a dialog.
func (s *State) History(peer PeerID) History {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.histories[peer]
	if !ok {
		return History{}
	}
	return History{Messages: slices.Clone(h.Messages), AtStart: h.AtStart, AtEnd: h.AtEnd}
}

// Message returns a loaded message.
func (s *State) Message(peer PeerID, id int) (Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.message(peer, id)
}

// Dialog returns a dialog.
func (s *State) Dialog(peer PeerID) (DialogView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ds, ok := s.dialogs[peer]
	if !ok {
		return DialogView{}, false
	}
	return s.view(ds), true
}

func (s *State) view(ds *dialogState) DialogView {
	v := DialogView{Dialog: ds.Dialog}
	if p, ok := s.peers[ds.Peer]; ok {
		cp := *p
		v.Peer = &cp
	}
	if ds.top != nil {
		top := *ds.top
		v.Top = &top
	}
	return v
}

func (ds *dialogState) sortDate() time.Time {
	var t time.Time
	if ds.top != nil {
		t = ds.top.Date
	}
	if ds.Draft.Date.After(t) {
		t = ds.Draft.Date
	}
	return t
}

// Dialogs returns the dialogs of a folder in list order: pinned first, then
// by the date of the last message or draft (tdesktop dialogs/dialogs_entry.cpp,
// Entry::updateChatListSortPosition). A nil folder lists the main list
// (not archived).
func (s *State) Dialogs(f *Folder, now time.Time) []DialogView {
	s.mu.Lock()
	defer s.mu.Unlock()

	type entry struct {
		ds     *dialogState
		pinned bool
		order  int
	}
	var entries []entry
	for _, ds := range s.dialogs {
		if f != nil && f.Archive {
			if ds.FolderID == ArchiveFolderID {
				entries = append(entries, entry{ds: ds, pinned: ds.Pinned, order: ds.pinnedOrder})
			}
			continue
		}
		if f == nil || f.Default {
			if ds.FolderID != 0 {
				continue
			}
			entries = append(entries, entry{ds: ds, pinned: ds.Pinned, order: ds.pinnedOrder})
			continue
		}
		if !s.inFolder(f, ds, now) {
			continue
		}
		i := slices.Index(f.Pinned, ds.Peer)
		entries = append(entries, entry{ds: ds, pinned: i >= 0, order: i})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		switch {
		case a.pinned && b.pinned:
			return a.order < b.order
		case a.pinned:
			return true
		case b.pinned:
			return false
		}
		da, db := a.ds.sortDate(), b.ds.sortDate()
		if !da.Equal(db) {
			return da.After(db)
		}
		return a.ds.TopMessage > b.ds.TopMessage
	})
	out := make([]DialogView, 0, len(entries))
	for _, e := range entries {
		out = append(out, s.view(e.ds))
	}
	return out
}

// inFolder implements the rules of a dialog filter, after tdesktop
// data/data_chat_filters.cpp (ChatFilter::contains).
func (s *State) inFolder(f *Folder, ds *dialogState, now time.Time) bool {
	id := ds.Peer
	if slices.Contains(f.Exclude, id) {
		return false
	}
	if slices.Contains(f.Pinned, id) || slices.Contains(f.Include, id) {
		return true
	}
	p, ok := s.peers[id]
	if !ok {
		return false
	}
	var match bool
	switch {
	case id.Kind == KindUser && p.Bot:
		match = f.Bots
	case id.Kind == KindUser && (p.Contact || p.Self):
		match = f.Contacts
	case id.Kind == KindUser:
		match = f.NonContacts
	case p.Broadcast:
		match = f.Broadcasts
	default:
		match = f.Groups
	}
	if !match {
		return false
	}
	if f.ExcludeMuted && ds.Muted(now) {
		return false
	}
	if f.ExcludeRead && !ds.Unread() && ds.UnreadMentions == 0 {
		return false
	}
	if f.ExcludeArchived && ds.FolderID == 1 {
		return false
	}
	return true
}

// SetFolders replaces the folder list.
func (s *State) SetFolders(filters []tg.DialogFilterClass) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders = s.folders[:0]
	for _, f := range filters {
		switch f := f.(type) {
		case *tg.DialogFilterDefault:
			s.folders = append(s.folders, Folder{Title: allChats, Default: true})
		case *tg.DialogFilter:
			s.folders = append(s.folders, Folder{
				ID:              f.ID,
				Title:           f.Title.Text,
				Contacts:        f.Contacts,
				NonContacts:     f.NonContacts,
				Groups:          f.Groups,
				Broadcasts:      f.Broadcasts,
				Bots:            f.Bots,
				ExcludeMuted:    f.ExcludeMuted,
				ExcludeRead:     f.ExcludeRead,
				ExcludeArchived: f.ExcludeArchived,
				Pinned:          inputPeerIDs(f.PinnedPeers),
				Include:         inputPeerIDs(f.IncludePeers),
				Exclude:         inputPeerIDs(f.ExcludePeers),
			})
		case *tg.DialogFilterChatlist:
			s.folders = append(s.folders, Folder{
				ID:      f.ID,
				Title:   f.Title.Text,
				Pinned:  inputPeerIDs(f.PinnedPeers),
				Include: inputPeerIDs(f.IncludePeers),
			})
		}
	}
	if !slices.ContainsFunc(s.folders, func(f Folder) bool { return f.Default }) {
		s.folders = append([]Folder{{Title: allChats, Default: true}}, s.folders...)
	}
	return Changes{Folders: true, Dialogs: true}
}

// Folders returns the folders, and the archive last when it has chats.
func (s *State) Folders() []Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.folders)
	if len(out) == 0 {
		out = []Folder{{Title: allChats, Default: true}}
	}
	for _, ds := range s.dialogs {
		if ds.FolderID == ArchiveFolderID {
			out = append(out, Folder{ID: -ArchiveFolderID, Title: archiveTitle, Archive: true})
			break
		}
	}
	return out
}

func inputPeerIDs(peers []tg.InputPeerClass) []PeerID {
	out := make([]PeerID, 0, len(peers))
	for _, p := range peers {
		switch p := p.(type) {
		case *tg.InputPeerUser:
			out = append(out, User(p.UserID))
		case *tg.InputPeerChat:
			out = append(out, Chat(p.ChatID))
		case *tg.InputPeerChannel:
			out = append(out, Channel(p.ChannelID))
		case *tg.InputPeerUserFromMessage:
			out = append(out, User(p.UserID))
		case *tg.InputPeerChannelFromMessage:
			out = append(out, Channel(p.ChannelID))
		}
	}
	return out
}

// Typing returns who is typing in a dialog at now.
func (s *State) Typing(peer PeerID, now time.Time) []Typing {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Typing
	for _, t := range s.typing[peer] {
		if t.Expires.After(now) {
			out = append(out, t)
		}
	}
	return out
}

// TypingNames returns "Alice is typing" style text, empty if nobody types.
func (s *State) TypingNames(peer PeerID, now time.Time) []string {
	typing := s.Typing(peer, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(typing))
	for _, t := range typing {
		out = append(out, s.name(t.User)+" is "+t.Action)
	}
	return out
}

// ReadInbox marks incoming messages up to maxID read, after our own
// messages.readHistory.
func (s *State) ReadInbox(peer PeerID, maxID int) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readInbox(peer, maxID, -1)
}

func (s *State) readInbox(peer PeerID, maxID, stillUnread int) Changes {
	ds, ok := s.dialogs[peer]
	if !ok {
		return Changes{}
	}
	if maxID > ds.ReadInboxMaxID {
		ds.ReadInboxMaxID = maxID
	}
	ds.UnreadMark = false
	switch {
	case stillUnread >= 0:
		ds.UnreadCount = stillUnread
	case maxID >= ds.TopMessage:
		ds.UnreadCount = 0
	default:
		// Count what is left among loaded messages; refresh for the exact
		// number when the history doesn't reach the end.
		h, ok := s.histories[peer]
		if !ok || !h.AtEnd {
			c := Changes{Dialogs: true}
			c.refresh(peer)
			return c
		}
		n := 0
		for _, m := range h.Messages {
			if !m.Out && m.ID > ds.ReadInboxMaxID && !m.IsService() {
				n++
			}
		}
		ds.UnreadCount = n
	}
	return Changes{Dialogs: true}
}

// SetUnreadMark sets the "marked as unread" flag of a dialog.
func (s *State) SetUnreadMark(peer PeerID, unread bool) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ds, ok := s.dialogs[peer]; ok {
		ds.UnreadMark = unread
	}
	return Changes{Dialogs: true}
}

// SetDraft sets the draft of a dialog after our own messages.saveDraft.
func (s *State) SetDraft(peer PeerID, d Draft) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ds, ok := s.dialogs[peer]; ok {
		ds.Draft = d
	}
	return Changes{Dialogs: true}
}

// AddMessage adds a message we sent, from the result of the call.
func (s *State) AddMessage(m tg.MessageClass) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newMessage(m)
}

// DeleteMessages removes messages of a dialog after our own delete.
func (s *State) DeleteMessages(peer PeerID, ids []int) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteMessages(peer, ids)
}
