package client

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"sync"
	"time"

	"github.com/go-faster/errors"
	"go.uber.org/zap"

	"github.com/gotd/td/tg"
)

// Page sizes.
const (
	dialogsPage = 100
	historyPage = 50
	// topicsPage: topics of a forum loaded at once.
	topicsPage = 100
	searchPage = 50
)

// Client fills a State with RPC results and updates, and tells the UI what
// changed.
type Client struct {
	api   *tg.Client
	state *State
	log   *zap.Logger
	now   func() time.Time

	mu      sync.Mutex
	pending Changes
	notify  chan struct{}

	// ctx is the client's lifetime, for background refreshes.
	ctx context.Context
}

// New creates a client. ctx bounds background work started by updates.
func New(ctx context.Context, api *tg.Client, state *State, lg *zap.Logger) *Client {
	if lg == nil {
		lg = zap.NewNop()
	}
	return &Client{
		api:    api,
		state:  state,
		log:    lg,
		now:    time.Now,
		notify: make(chan struct{}, 1),
		ctx:    ctx,
	}
}

// State returns the state.
func (c *Client) State() *State { return c.state }

// Notify receives a value when there are changes to take.
func (c *Client) Notify() <-chan struct{} { return c.notify }

// TakeChanges returns the changes since the last call.
func (c *Client) TakeChanges() Changes {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.pending
	c.pending = Changes{}
	return ch
}

func (c *Client) publish(ch Changes) {
	if ch.Empty() {
		return
	}
	if len(ch.Refresh) > 0 {
		peers := ch.Refresh
		go func() {
			if err := c.RefreshDialogs(c.ctx, peers); err != nil && c.ctx.Err() == nil {
				c.log.Warn("Refresh dialogs", zap.Error(err))
			}
		}()
	}
	for _, peer := range ch.RefetchPins {
		go func() {
			if err := c.LoadPinned(c.ctx, peer); err != nil && c.ctx.Err() == nil {
				c.log.Warn("Load pinned", zap.Error(err))
			}
		}()
	}
	if ch.RefetchFolders {
		go func() {
			if err := c.LoadFolders(c.ctx); err != nil && c.ctx.Err() == nil {
				c.log.Warn("Load folders", zap.Error(err))
			}
		}()
	}
	c.mu.Lock()
	c.pending.Merge(ch)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

// Handle implements telegram.UpdateHandler: it takes updates from the
// updates manager.
func (c *Client) Handle(_ context.Context, u tg.UpdatesClass) error {
	c.applyUpdates(u)
	return nil
}

func (c *Client) applyUpdates(u tg.UpdatesClass) {
	now := c.now()
	switch u := u.(type) {
	case *tg.Updates:
		c.publish(c.state.ApplyUpdates(u.Updates, u.Users, u.Chats, now))
	case *tg.UpdatesCombined:
		c.publish(c.state.ApplyUpdates(u.Updates, u.Users, u.Chats, now))
	case *tg.UpdateShort:
		c.publish(c.state.ApplyUpdates([]tg.UpdateClass{u.Update}, nil, nil, now))
	}
}

func randomID() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:])) //nolint:gosec // random bits
}

// Init loads the account's user.
func (c *Client) Init(ctx context.Context) error {
	users, err := c.api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUserSelf{}})
	if err != nil {
		return errors.Wrap(err, "users.getUsers")
	}
	for _, u := range users {
		if u, ok := u.(*tg.User); ok {
			c.state.SetSelf(u)
			return nil
		}
	}
	return errors.New("no self user")
}

func (c *Client) input(peer PeerID) (tg.InputPeerClass, error) {
	p, ok := c.state.Peer(peer)
	if !ok {
		return nil, errors.Errorf("unknown peer %s", peer)
	}
	return p.Input(), nil
}

func (c *Client) inputChannel(peer PeerID) (*tg.InputChannel, error) {
	p, ok := c.state.Peer(peer)
	if !ok || peer.Kind != KindChannel {
		return nil, errors.Errorf("unknown channel %s", peer)
	}
	return &tg.InputChannel{ChannelID: p.ID.ID, AccessHash: p.AccessHash}, nil
}

// LoadDialogs loads the dialog list page by page, publishing each page,
// then the archive. pause is waited between pages, to spread the requests.
func (c *Client) LoadDialogs(ctx context.Context, pause time.Duration) error {
	if err := c.loadDialogs(ctx, 0, pause); err != nil {
		return err
	}
	return c.loadDialogs(ctx, ArchiveFolderID, pause)
}

func (c *Client) loadDialogs(ctx context.Context, folder int, pause time.Duration) error {
	req := &tg.MessagesGetDialogsRequest{
		OffsetPeer: &tg.InputPeerEmpty{},
		Limit:      dialogsPage,
	}
	if folder != 0 {
		req.SetFolderID(folder)
	}
	for {
		r, err := c.api.MessagesGetDialogs(ctx, req)
		if err != nil {
			return errors.Wrap(err, "messages.getDialogs")
		}
		d, ok := r.AsModified()
		if !ok {
			return nil
		}
		_, slice := r.(*tg.MessagesDialogsSlice)
		last := !slice || len(d.GetDialogs()) < dialogsPage
		c.publish(c.state.ApplyDialogs(d.GetDialogs(), d.GetMessages(), d.GetUsers(), d.GetChats(), last && folder == 0))
		if last {
			return nil
		}
		next, ok := nextDialogsOffset(d.GetDialogs(), d.GetMessages(), c.state)
		if !ok {
			return nil
		}
		req.OffsetID, req.OffsetDate, req.OffsetPeer = next.id, next.date, next.peer
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

type dialogsOffset struct {
	id, date int
	peer     tg.InputPeerClass
}

// nextDialogsOffset is the offset after the last dialog of a page, as
// gotd's query/dialogs iterator computes it.
func nextDialogsOffset(dialogs []tg.DialogClass, messages []tg.MessageClass, st *State) (dialogsOffset, bool) {
	if len(dialogs) == 0 {
		return dialogsOffset{}, false
	}
	d, ok := dialogs[len(dialogs)-1].(*tg.Dialog)
	if !ok {
		return dialogsOffset{}, false
	}
	id := PeerIDOf(d.Peer)
	p, ok := st.Peer(id)
	if !ok {
		return dialogsOffset{}, false
	}
	off := dialogsOffset{id: d.TopMessage, peer: p.Input()}
	for _, m := range messages {
		if m, ok := m.(*tg.Message); ok && m.ID == d.TopMessage && PeerIDOf(m.PeerID) == id {
			off.date = m.Date
		}
		if m, ok := m.(*tg.MessageService); ok && m.ID == d.TopMessage && PeerIDOf(m.PeerID) == id {
			off.date = m.Date
		}
	}
	return off, true
}

// RefreshDialogs fetches dialogs again.
func (c *Client) RefreshDialogs(ctx context.Context, peers []PeerID) error {
	var in []tg.InputDialogPeerClass
	for _, p := range peers {
		ip, err := c.input(p)
		if err != nil {
			continue
		}
		in = append(in, &tg.InputDialogPeer{Peer: ip})
	}
	if len(in) == 0 {
		return nil
	}
	r, err := c.api.MessagesGetPeerDialogs(ctx, in)
	if err != nil {
		return errors.Wrap(err, "messages.getPeerDialogs")
	}
	ch := c.state.ApplyDialogs(r.Dialogs, r.Messages, r.Users, r.Chats, false)
	c.publish(ch)
	return nil
}

// LoadFolders loads the dialog filters.
func (c *Client) LoadFolders(ctx context.Context) error {
	r, err := c.api.MessagesGetDialogFilters(ctx)
	if err != nil {
		return errors.Wrap(err, "messages.getDialogFilters")
	}
	c.publish(c.state.SetFolders(r.Filters))
	return nil
}

// LoadHistory loads a page of a dialog's history.
func (c *Client) LoadHistory(ctx context.Context, peer PeerID, mode HistoryMode, anchor int) error {
	return c.LoadThread(ctx, peer, 0, mode, anchor)
}

// LoadThread loads a page of the history of a forum topic, or of the whole
// dialog for topic 0: older or newer than the loaded range, or around
// anchor (the newest messages for 0).
func (c *Client) LoadThread(ctx context.Context, peer PeerID, topic int, mode HistoryMode, anchor int) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	var offsetID, addOffset int
	h := c.state.Thread(peer, topic)
	switch mode {
	case Older:
		if len(h.Messages) == 0 {
			return c.LoadThread(ctx, peer, topic, Around, 0)
		}
		offsetID = h.Messages[0].ID
	case Newer:
		if len(h.Messages) == 0 {
			return c.LoadThread(ctx, peer, topic, Around, 0)
		}
		// The page after the newest loaded message.
		offsetID = h.Messages[len(h.Messages)-1].ID + 1
		addOffset = -historyPage
	case Around:
		if anchor != 0 {
			offsetID = anchor
			addOffset = -historyPage / 2
		}
	}
	var r tg.MessagesMessagesClass
	if topic == 0 {
		r, err = c.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer: ip, OffsetID: offsetID, AddOffset: addOffset, Limit: historyPage,
		})
		if err != nil {
			return errors.Wrap(err, "messages.getHistory")
		}
	} else {
		r, err = c.api.MessagesGetReplies(ctx, &tg.MessagesGetRepliesRequest{
			Peer: ip, MsgID: topic, OffsetID: offsetID, AddOffset: addOffset, Limit: historyPage,
		})
		if err != nil {
			return errors.Wrap(err, "messages.getReplies")
		}
	}
	m, ok := r.AsModified()
	if !ok {
		return nil
	}
	msgs := m.GetMessages()
	var atStart, atEnd bool
	switch mode {
	case Older:
		atStart = len(msgs) < historyPage
	case Newer:
		atEnd = len(msgs) < historyPage
	case Around:
		if anchor == 0 {
			atEnd = true
			atStart = len(msgs) < historyPage
		} else {
			var newer, older int
			for _, msg := range msgs {
				if msg.GetID() >= anchor {
					newer++
				} else {
					older++
				}
			}
			atEnd = newer < historyPage/2
			atStart = older < historyPage/2
		}
	}
	if topic == 0 {
		c.publish(c.state.ApplyHistory(peer, msgs, m.GetUsers(), m.GetChats(), mode, atStart, atEnd))
	} else {
		c.publish(c.state.ApplyTopicHistory(peer, topic, msgs, m.GetUsers(), m.GetChats(), mode, atStart, atEnd))
	}
	return nil
}

// LoadTopics loads the topics of a forum.
func (c *Client) LoadTopics(ctx context.Context, peer PeerID) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	res, err := c.api.MessagesGetForumTopics(ctx, &tg.MessagesGetForumTopicsRequest{Peer: ip, Limit: topicsPage})
	if err != nil {
		return errors.Wrap(err, "messages.getForumTopics")
	}
	c.publish(c.state.ApplyTopics(peer, res))
	return nil
}

// ReadTopic marks a forum topic read up to maxID.
func (c *Client) ReadTopic(ctx context.Context, peer PeerID, topic, maxID int) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	if _, err := c.api.MessagesReadDiscussion(ctx, &tg.MessagesReadDiscussionRequest{
		Peer: ip, MsgID: topic, ReadMaxID: maxID,
	}); err != nil {
		return errors.Wrap(err, "messages.readDiscussion")
	}
	c.state.mu.Lock()
	ch := c.state.readTopic(peer, topic, maxID)
	c.state.mu.Unlock()
	c.publish(ch)
	return nil
}

// Send sends a text message, replying to replyTo if not 0.
func (c *Client) Send(ctx context.Context, peer PeerID, text string, replyTo int) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	req := &tg.MessagesSendMessageRequest{
		Peer:       ip,
		Message:    text,
		RandomID:   randomID(),
		ClearDraft: true,
	}
	if replyTo != 0 {
		req.SetReplyTo(&tg.InputReplyToMessage{ReplyToMsgID: replyTo})
	}
	r, err := c.api.MessagesSendMessage(ctx, req)
	if err != nil {
		return errors.Wrap(err, "messages.sendMessage")
	}
	if s, ok := r.(*tg.UpdateShortSentMessage); ok {
		c.publish(c.state.AddMessage(c.sentMessage(peer, req, s)))
		c.publish(c.state.SetDraft(peer, Draft{}))
		return nil
	}
	c.applyUpdates(r)
	c.publish(c.state.SetDraft(peer, Draft{}))
	return nil
}

// sentMessage builds the message of an updateShortSentMessage, which has
// only the id, date and entities (tglog sent.go does the same).
func (c *Client) sentMessage(peer PeerID, req *tg.MessagesSendMessageRequest, s *tg.UpdateShortSentMessage) *tg.Message {
	self := c.state.Self()
	var p tg.PeerClass
	switch peer.Kind {
	case KindUser:
		p = &tg.PeerUser{UserID: peer.ID}
	case KindChat:
		p = &tg.PeerChat{ChatID: peer.ID}
	case KindChannel:
		p = &tg.PeerChannel{ChannelID: peer.ID}
	}
	msg := &tg.Message{ID: s.ID, PeerID: p, Date: s.Date, Message: req.Message, Out: peer != self}
	msg.SetFromID(&tg.PeerUser{UserID: self.ID})
	if len(s.Entities) > 0 {
		msg.SetEntities(s.Entities)
	} else if len(req.Entities) > 0 {
		msg.SetEntities(req.Entities)
	}
	if media, ok := s.GetMedia(); ok {
		msg.SetMedia(media)
	}
	if r, ok := req.ReplyTo.(*tg.InputReplyToMessage); ok {
		msg.SetReplyTo(&tg.MessageReplyHeader{ReplyToMsgID: r.ReplyToMsgID})
	}
	return msg
}

// Edit changes the text of a message.
func (c *Client) Edit(ctx context.Context, peer PeerID, id int, text string) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	req := &tg.MessagesEditMessageRequest{Peer: ip, ID: id}
	req.SetMessage(text)
	r, err := c.api.MessagesEditMessage(ctx, req)
	if err != nil {
		return errors.Wrap(err, "messages.editMessage")
	}
	c.applyUpdates(r)
	return nil
}

// Delete deletes messages, for everyone when revoke is set.
func (c *Client) Delete(ctx context.Context, peer PeerID, ids []int, revoke bool) error {
	if peer.Kind == KindChannel {
		ch, err := c.inputChannel(peer)
		if err != nil {
			return err
		}
		if _, err := c.api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{Channel: ch, ID: ids}); err != nil {
			return errors.Wrap(err, "channels.deleteMessages")
		}
	} else {
		if _, err := c.api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{Revoke: revoke, ID: ids}); err != nil {
			return errors.Wrap(err, "messages.deleteMessages")
		}
	}
	c.publish(c.state.DeleteMessages(peer, ids))
	return nil
}

// Forward forwards messages to another dialog.
func (c *Client) Forward(ctx context.Context, from PeerID, ids []int, to PeerID) error {
	fromPeer, err := c.input(from)
	if err != nil {
		return err
	}
	toPeer, err := c.input(to)
	if err != nil {
		return err
	}
	rnd := make([]int64, len(ids))
	for i := range rnd {
		rnd[i] = randomID()
	}
	r, err := c.api.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
		FromPeer: fromPeer,
		ID:       ids,
		RandomID: rnd,
		ToPeer:   toPeer,
	})
	if err != nil {
		return errors.Wrap(err, "messages.forwardMessages")
	}
	c.applyUpdates(r)
	return nil
}

// ReadHistory marks incoming messages up to maxID read.
func (c *Client) ReadHistory(ctx context.Context, peer PeerID, maxID int) error {
	if peer.Kind == KindChannel {
		ch, err := c.inputChannel(peer)
		if err != nil {
			return err
		}
		if _, err := c.api.ChannelsReadHistory(ctx, &tg.ChannelsReadHistoryRequest{Channel: ch, MaxID: maxID}); err != nil {
			return errors.Wrap(err, "channels.readHistory")
		}
	} else {
		ip, err := c.input(peer)
		if err != nil {
			return err
		}
		if _, err := c.api.MessagesReadHistory(ctx, &tg.MessagesReadHistoryRequest{Peer: ip, MaxID: maxID}); err != nil {
			return errors.Wrap(err, "messages.readHistory")
		}
	}
	c.publish(c.state.ReadInbox(peer, maxID))
	return nil
}

// SaveDraft saves the draft of a dialog; empty text clears it.
func (c *Client) SaveDraft(ctx context.Context, peer PeerID, text string, replyTo int) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	req := &tg.MessagesSaveDraftRequest{Peer: ip, Message: text}
	if replyTo != 0 && text != "" {
		req.SetReplyTo(&tg.InputReplyToMessage{ReplyToMsgID: replyTo})
	}
	if _, err := c.api.MessagesSaveDraft(ctx, req); err != nil {
		return errors.Wrap(err, "messages.saveDraft")
	}
	d := Draft{Text: text, ReplyTo: replyTo, Date: c.now()}
	if text == "" {
		d = Draft{}
	}
	c.publish(c.state.SetDraft(peer, d))
	return nil
}

// SetTyping tells the dialog we are typing.
func (c *Client) SetTyping(ctx context.Context, peer PeerID) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	if _, err := c.api.MessagesSetTyping(ctx, &tg.MessagesSetTypingRequest{
		Peer:   ip,
		Action: &tg.SendMessageTypingAction{},
	}); err != nil {
		return errors.Wrap(err, "messages.setTyping")
	}
	return nil
}

// SearchResult is a found message with its dialog.
type SearchResult struct {
	Message Message
	Dialog  PeerID
}

func (c *Client) searchResults(m tg.ModifiedMessagesMessages) []SearchResult {
	c.state.ApplyEntities(m.GetUsers(), m.GetChats())
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	var out []SearchResult
	for _, raw := range m.GetMessages() {
		msg, ok := c.state.convert(raw)
		if !ok {
			continue
		}
		out = append(out, SearchResult{Message: msg, Dialog: msg.Peer})
	}
	return out
}

// Search searches messages of a dialog, newest first.
func (c *Client) Search(ctx context.Context, peer PeerID, q string) ([]SearchResult, error) {
	ip, err := c.input(peer)
	if err != nil {
		return nil, err
	}
	r, err := c.api.MessagesSearch(ctx, &tg.MessagesSearchRequest{
		Peer:   ip,
		Q:      q,
		Filter: &tg.InputMessagesFilterEmpty{},
		Limit:  searchPage,
	})
	if err != nil {
		return nil, errors.Wrap(err, "messages.search")
	}
	m, ok := r.AsModified()
	if !ok {
		return nil, nil
	}
	return c.searchResults(m), nil
}

// SearchGlobal searches messages of all dialogs, newest first.
func (c *Client) SearchGlobal(ctx context.Context, q string) ([]SearchResult, error) {
	r, err := c.api.MessagesSearchGlobal(ctx, &tg.MessagesSearchGlobalRequest{
		Q:          q,
		Filter:     &tg.InputMessagesFilterEmpty{},
		OffsetPeer: &tg.InputPeerEmpty{},
		Limit:      searchPage,
	})
	if err != nil {
		return nil, errors.Wrap(err, "messages.searchGlobal")
	}
	m, ok := r.AsModified()
	if !ok {
		return nil, nil
	}
	return c.searchResults(m), nil
}

// pinnedLimit is how many pinned messages of a dialog are fetched.
const pinnedLimit = 100

// LoadPinned fetches the pinned messages of a dialog.
func (c *Client) LoadPinned(ctx context.Context, peer PeerID) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	r, err := c.api.MessagesSearch(ctx, &tg.MessagesSearchRequest{
		Peer:   ip,
		Filter: &tg.InputMessagesFilterPinned{},
		Limit:  pinnedLimit,
	})
	if err != nil {
		return errors.Wrap(err, "messages.search")
	}
	m, ok := r.AsModified()
	if !ok {
		return nil
	}
	c.publish(c.state.SetPinned(peer, m.GetMessages(), m.GetUsers(), m.GetChats()))
	return nil
}

// Pin pins a message, or unpins it. In private chats oneSide pins it only
// for us.
func (c *Client) Pin(ctx context.Context, peer PeerID, id int, unpin, oneSide bool) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	r, err := c.api.MessagesUpdatePinnedMessage(ctx, &tg.MessagesUpdatePinnedMessageRequest{
		Peer:      ip,
		ID:        id,
		Unpin:     unpin,
		PmOneside: oneSide && peer.Kind == KindUser,
	})
	if err != nil {
		return errors.Wrap(err, "messages.updatePinnedMessage")
	}
	c.applyUpdates(r)
	return nil
}

// React sets our reaction to a message; an empty emoji removes it.
func (c *Client) React(ctx context.Context, peer PeerID, id int, emoji string) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	req := &tg.MessagesSendReactionRequest{Peer: ip, MsgID: id}
	if emoji != "" {
		// Telegram Desktop also adds the reaction to the recent list.
		req.SetReaction([]tg.ReactionClass{&tg.ReactionEmoji{Emoticon: emoji}})
		req.AddToRecent = true
	}
	r, err := c.api.MessagesSendReaction(ctx, req)
	if err != nil {
		return errors.Wrap(err, "messages.sendReaction")
	}
	c.applyUpdates(r)
	return nil
}

// Archive moves a dialog to the archive, or back to the main list.
func (c *Client) Archive(ctx context.Context, peer PeerID, archived bool) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	folder := 0
	if archived {
		folder = ArchiveFolderID
	}
	r, err := c.api.FoldersEditPeerFolders(ctx, []tg.InputFolderPeer{{Peer: ip, FolderID: folder}})
	if err != nil {
		return errors.Wrap(err, "folders.editPeerFolders")
	}
	c.applyUpdates(r)
	return nil
}
