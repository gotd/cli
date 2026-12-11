package client

import (
	"slices"
	"time"

	"github.com/gotd/td/tg"
)

// ApplyUpdates applies a batch of updates with their entities, as the
// updates manager delivers them (after gaps are filled). now is the time
// they arrived, for typing timeouts.
func (s *State) ApplyUpdates(updates []tg.UpdateClass, users []tg.UserClass, chats []tg.ChatClass, now time.Time) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(users, chats)
	var c Changes
	for _, u := range updates {
		c.Merge(s.applyUpdate(u, now))
	}
	return c
}

func (s *State) applyUpdate(u tg.UpdateClass, now time.Time) Changes {
	switch u := u.(type) {
	case *tg.UpdateNewMessage:
		return s.newMessage(u.Message)
	case *tg.UpdateNewChannelMessage:
		return s.newMessage(u.Message)
	case *tg.UpdateEditMessage:
		return s.editMessage(u.Message)
	case *tg.UpdateEditChannelMessage:
		return s.editMessage(u.Message)
	case *tg.UpdateDeleteMessages:
		return s.deleteIndexed(u.Messages)
	case *tg.UpdateDeleteChannelMessages:
		return s.deleteMessages(Channel(u.ChannelID), u.Messages)
	case *tg.UpdateReadHistoryInbox:
		return s.readInbox(PeerIDOf(u.Peer), u.MaxID, u.StillUnreadCount)
	case *tg.UpdateReadChannelInbox:
		return s.readInbox(Channel(u.ChannelID), u.MaxID, u.StillUnreadCount)
	case *tg.UpdateReadHistoryOutbox:
		return s.readOutbox(PeerIDOf(u.Peer), u.MaxID)
	case *tg.UpdateReadChannelOutbox:
		return s.readOutbox(Channel(u.ChannelID), u.MaxID)
	case *tg.UpdateReadChannelDiscussionInbox:
		return s.readTopic(Channel(u.ChannelID), u.TopMsgID, u.ReadMaxID)
	case *tg.UpdateReadChannelDiscussionOutbox:
		return s.readTopicOutbox(Channel(u.ChannelID), u.TopMsgID, u.ReadMaxID)
	case *tg.UpdateUserTyping:
		return s.setTyping(User(u.UserID), User(u.UserID), u.Action, now)
	case *tg.UpdateChatUserTyping:
		return s.setTyping(Chat(u.ChatID), PeerIDOf(u.FromID), u.Action, now)
	case *tg.UpdateChannelUserTyping:
		return s.setTyping(Channel(u.ChannelID), PeerIDOf(u.FromID), u.Action, now)
	case *tg.UpdatePinnedMessages:
		return s.pinMessages(PeerIDOf(u.Peer), u.Messages, u.Pinned)
	case *tg.UpdatePinnedChannelMessages:
		return s.pinMessages(Channel(u.ChannelID), u.Messages, u.Pinned)
	case *tg.UpdateMessageReactions:
		if u.TopMsgID != 0 {
			return Changes{}
		}
		return s.messageReactions(PeerIDOf(u.Peer), u.MsgID, u.Reactions)
	case *tg.UpdateMessagePoll:
		return s.messagePoll(u)
	case *tg.UpdateDialogFilter, *tg.UpdateDialogFilters, *tg.UpdateDialogFilterOrder:
		return Changes{RefetchFolders: true}
	case *tg.UpdateChannelTooLong:
		var c Changes
		c.refresh(Channel(u.ChannelID))
		if h, ok := s.histories[Channel(u.ChannelID)]; ok && h.AtEnd {
			h.AtEnd = false
			c.history(Channel(u.ChannelID))
		}
		s.eachThread(Channel(u.ChannelID), func(h *History) { h.AtEnd = false })
		return c
	case *tg.UpdateChannel:
		// Rights, title or membership changed: the entity came along. A
		// channel we were just added to has no dialog yet: fetch it.
		c := Changes{Dialogs: true}
		if _, ok := s.dialogs[Channel(u.ChannelID)]; !ok {
			c.refresh(Channel(u.ChannelID))
		}
		return c
	default:
		return s.applyDialogUpdate(u)
	}
}

// applyDialogUpdate applies updates of peers and dialog settings.
func (s *State) applyDialogUpdate(u tg.UpdateClass) Changes {
	switch u := u.(type) {
	case *tg.UpdateUserStatus:
		if p, ok := s.peers[User(u.UserID)]; ok {
			p.Status = statusOf(u.Status)
		}
		return Changes{Dialogs: true}
	case *tg.UpdateUserName:
		if p, ok := s.peers[User(u.UserID)]; ok {
			p.Name = joinName(u.FirstName, u.LastName)
			for _, un := range u.Usernames {
				if un.Active {
					p.Username = un.Username
					break
				}
			}
		}
		return Changes{Dialogs: true}
	case *tg.UpdateDraftMessage:
		if ds, ok := s.dialogs[PeerIDOf(u.Peer)]; ok && u.TopMsgID == 0 {
			ds.Draft = draftOf(u.Draft)
		}
		return Changes{Dialogs: true}
	case *tg.UpdateDialogPinned:
		return s.dialogPinned(u)
	case *tg.UpdatePinnedDialogs:
		return s.pinnedDialogs(u)
	case *tg.UpdateDialogUnreadMark:
		if p, ok := u.Peer.(*tg.DialogPeer); ok {
			if ds, ok := s.dialogs[PeerIDOf(p.Peer)]; ok {
				ds.UnreadMark = u.Unread
			}
		}
		return Changes{Dialogs: true}
	case *tg.UpdateNotifySettings:
		if p, ok := u.Peer.(*tg.NotifyPeer); ok {
			if ds, ok := s.dialogs[PeerIDOf(p.Peer)]; ok {
				ds.MuteUntil = unixTime(u.NotifySettings.MuteUntil)
			}
		}
		return Changes{Dialogs: true}
	case *tg.UpdateFolderPeers:
		return s.folderPeers(u.FolderPeers)
	default:
		return Changes{}
	}
}

func (s *State) newMessage(m tg.MessageClass) Changes {
	msg, ok := s.convert(m)
	if !ok {
		return Changes{}
	}
	s.indexMessage(&msg)
	var c Changes
	c.Dialogs = true
	ds, ok := s.dialogs[msg.Peer]
	if !ok {
		// A dialog we haven't loaded: new chat, or beyond the loaded part of
		// the list. Show it now, fetch its counters.
		ds = &dialogState{Dialog: Dialog{Peer: msg.Peer}}
		s.dialogs[msg.Peer] = ds
		c.refresh(msg.Peer)
	}
	if msg.ID >= ds.TopMessage {
		ds.TopMessage = msg.ID
		top := msg
		ds.top = &top
	}
	if !msg.Out && msg.ID > ds.ReadInboxMaxID && msg.Peer != s.self {
		ds.UnreadCount++
		if msg.Mentioned {
			ds.UnreadMentions++
		}
	}
	if msg.Out && msg.ID > ds.ReadInboxMaxID {
		// Sending reads everything before (tdesktop
		// History::outboxRead / inboxRead on send).
		ds.ReadInboxMaxID = msg.ID
		ds.UnreadCount = 0
	}
	// Typing ends with the message.
	if t := s.typing[msg.Peer]; len(t) > 0 {
		from := msg.From
		if from.IsZero() {
			from = msg.Peer
		}
		s.typing[msg.Peer] = slices.DeleteFunc(t, func(t Typing) bool { return t.User == from })
		c.Typing = true
	}
	if h, ok := s.histories[msg.Peer]; ok && h.AtEnd {
		h.Messages = mergeMessages(h.Messages, []Message{msg})
		c.history(msg.Peer)
	}
	if p, ok := s.peers[msg.Peer]; ok && p.Forum {
		s.addToTopic(msg, &c)
	} else if msg.TopicID != 0 {
		// A reply joins its thread, if loaded.
		if h, ok := s.threads[threadKey{peer: msg.Peer, topic: msg.TopicID}]; ok && h.AtEnd {
			h.Messages = mergeMessages(h.Messages, []Message{msg})
			c.history(msg.Peer)
		}
	}
	return c
}

func (s *State) editMessage(m tg.MessageClass) Changes {
	msg, ok := s.convert(m)
	if !ok {
		return Changes{}
	}
	return s.updateMessage(msg.Peer, msg.ID, func(m *Message) { *m = msg })
}

// deleteIndexed removes messages of private chats and basic groups by id.
func (s *State) deleteIndexed(ids []int) Changes {
	byPeer := map[PeerID][]int{}
	for _, id := range ids {
		if peer, ok := s.index[id]; ok {
			byPeer[peer] = append(byPeer[peer], id)
		}
	}
	var c Changes
	for peer, ids := range byPeer {
		c.Merge(s.deleteMessages(peer, ids))
	}
	return c
}

func (s *State) deleteMessages(peer PeerID, ids []int) Changes {
	var c Changes
	if peer.Kind != KindChannel {
		for _, id := range ids {
			delete(s.index, id)
		}
	}
	if h, ok := s.histories[peer]; ok {
		n := len(h.Messages)
		h.Messages = slices.DeleteFunc(h.Messages, func(m Message) bool { return slices.Contains(ids, m.ID) })
		if len(h.Messages) != n {
			c.history(peer)
		}
	}
	s.eachThread(peer, func(h *History) {
		n := len(h.Messages)
		h.Messages = slices.DeleteFunc(h.Messages, func(m Message) bool { return slices.Contains(ids, m.ID) })
		if len(h.Messages) != n {
			c.history(peer)
		}
	})
	c.Merge(s.unpinDeleted(peer, ids))
	ds, ok := s.dialogs[peer]
	if !ok {
		return c
	}
	c.Dialogs = true
	unreadGone := false
	for _, id := range ids {
		if id > ds.ReadInboxMaxID {
			unreadGone = true
		}
	}
	if !slices.Contains(ids, ds.TopMessage) {
		if unreadGone && ds.UnreadCount > 0 {
			c.refresh(peer)
		}
		return c
	}
	// The top message is gone: the newest remaining loaded one takes its
	// place, or the dialog is fetched again.
	if h, ok := s.histories[peer]; ok && h.AtEnd && len(h.Messages) > 0 {
		last := h.Messages[len(h.Messages)-1]
		ds.TopMessage = last.ID
		ds.top = &last
		if unreadGone && ds.UnreadCount > 0 {
			c.refresh(peer)
		}
		return c
	}
	if h, ok := s.histories[peer]; ok && h.AtEnd && h.AtStart && len(h.Messages) == 0 {
		// Everything is gone.
		ds.TopMessage = 0
		ds.top = nil
		ds.UnreadCount = 0
		return c
	}
	c.refresh(peer)
	return c
}

func (s *State) readOutbox(peer PeerID, maxID int) Changes {
	ds, ok := s.dialogs[peer]
	if !ok {
		return Changes{}
	}
	if maxID > ds.ReadOutboxMaxID {
		ds.ReadOutboxMaxID = maxID
	}
	c := Changes{Dialogs: true}
	c.history(peer)
	return c
}

// typingAction describes a typing action, nil for a cancel.
func typingAction(a tg.SendMessageActionClass) (string, bool) {
	switch a.(type) {
	case *tg.SendMessageCancelAction:
		return "", false
	case *tg.SendMessageTypingAction:
		return "typing", true
	case *tg.SendMessageRecordVideoAction, *tg.SendMessageRecordRoundAction:
		return "recording a video", true
	case *tg.SendMessageUploadVideoAction, *tg.SendMessageUploadRoundAction:
		return "sending a video", true
	case *tg.SendMessageRecordAudioAction:
		return "recording a voice message", true
	case *tg.SendMessageUploadAudioAction:
		return "sending a voice message", true
	case *tg.SendMessageUploadPhotoAction:
		return "sending a photo", true
	case *tg.SendMessageUploadDocumentAction:
		return "sending a file", true
	case *tg.SendMessageGeoLocationAction:
		return "choosing a location", true
	case *tg.SendMessageChooseContactAction:
		return "choosing a contact", true
	case *tg.SendMessageChooseStickerAction:
		return "choosing a sticker", true
	case *tg.SendMessageGamePlayAction:
		return "playing a game", true
	case *tg.SpeakingInGroupCallAction:
		return "speaking", true
	case *tg.SendMessageHistoryImportAction, *tg.SendMessageEmojiInteraction,
		*tg.SendMessageEmojiInteractionSeen:
		return "", false
	default:
		return "typing", true
	}
}

func (s *State) setTyping(peer, user PeerID, a tg.SendMessageActionClass, now time.Time) Changes {
	if user == s.self {
		return Changes{}
	}
	list := slices.DeleteFunc(s.typing[peer], func(t Typing) bool {
		return t.User == user || !t.Expires.After(now)
	})
	if action, ok := typingAction(a); ok {
		list = append(list, Typing{User: user, Action: action, Expires: now.Add(typingTimeout)})
	}
	if len(list) == 0 {
		delete(s.typing, peer)
	} else {
		s.typing[peer] = list
	}
	return Changes{Typing: true}
}

func (s *State) dialogPinned(u *tg.UpdateDialogPinned) Changes {
	p, ok := u.Peer.(*tg.DialogPeer)
	if !ok {
		return Changes{}
	}
	ds, ok := s.dialogs[PeerIDOf(p.Peer)]
	if !ok {
		var c Changes
		c.refresh(PeerIDOf(p.Peer))
		return c
	}
	ds.Pinned = u.Pinned
	if u.Pinned {
		// A newly pinned dialog goes on top.
		lowest := 0
		for _, other := range s.dialogs {
			if other.Pinned && other != ds && other.pinnedOrder <= lowest {
				lowest = other.pinnedOrder - 1
			}
		}
		ds.pinnedOrder = lowest
	}
	return Changes{Dialogs: true}
}

func (s *State) pinnedDialogs(u *tg.UpdatePinnedDialogs) Changes {
	order, ok := u.GetOrder()
	if !ok {
		// The order is unknown: the client fetches the pinned dialogs.
		return Changes{Dialogs: true}
	}
	var c Changes
	pinned := map[PeerID]int{}
	for i, dp := range order {
		if p, ok := dp.(*tg.DialogPeer); ok {
			pinned[PeerIDOf(p.Peer)] = i
		}
	}
	for id, ds := range s.dialogs {
		if ds.FolderID != u.FolderID {
			continue
		}
		i, ok := pinned[id]
		ds.Pinned = ok
		ds.pinnedOrder = i
	}
	for id := range pinned {
		if _, ok := s.dialogs[id]; !ok {
			c.refresh(id)
		}
	}
	c.Dialogs = true
	return c
}

// folderPeers moves dialogs between the main list and the archive.
func (s *State) folderPeers(peers []tg.FolderPeer) Changes {
	c := Changes{Dialogs: true, Folders: true}
	for _, fp := range peers {
		if ds, ok := s.dialogs[PeerIDOf(fp.Peer)]; ok {
			ds.FolderID = fp.FolderID
		} else {
			c.refresh(PeerIDOf(fp.Peer))
		}
	}
	return c
}
