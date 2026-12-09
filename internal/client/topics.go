package client

import (
	"context"
	"slices"

	"github.com/go-faster/errors"

	"github.com/gotd/td/tg"
)

// threadKey is the history of one forum topic.
type threadKey struct {
	peer  PeerID
	topic int
}

// eachThread calls f with every loaded topic history of a forum. Caller
// holds mu.
func (s *State) eachThread(peer PeerID, f func(h *History)) {
	for k, h := range s.threads {
		if k.peer == peer {
			f(h)
		}
	}
}

// topicOf converts a forum topic.
func (s *State) topicOf(t *tg.ForumTopic) Topic {
	return Topic{
		ID:              t.ID,
		Title:           t.Title,
		IconColor:       t.IconColor,
		Closed:          t.Closed,
		TopMessage:      t.TopMessage,
		ReadInboxMaxID:  t.ReadInboxMaxID,
		ReadOutboxMaxID: t.ReadOutboxMaxID,
		UnreadCount:     t.UnreadCount,
	}
}

// ApplyTopics stores the topics of a forum, as messages.getForumTopics
// returns them: those with the newest message first.
func (s *State) ApplyTopics(peer PeerID, res *tg.MessagesForumTopics) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(res.Users, res.Chats)

	tops := map[int]Message{}
	for _, m := range res.Messages {
		if msg, ok := s.convert(m); ok && msg.Peer == peer {
			tops[msg.ID] = msg
		}
	}
	topics := make([]Topic, 0, len(res.Topics))
	for _, t := range res.Topics {
		ft, ok := t.(*tg.ForumTopic)
		if !ok {
			continue
		}
		topic := s.topicOf(ft)
		if m, ok := tops[topic.TopMessage]; ok {
			topic.Top = &m
		}
		topics = append(topics, topic)
	}
	s.topics[peer] = topics
	return Changes{Dialogs: true}
}

// Topics returns the loaded topics of a forum, those with the newest
// message first.
func (s *State) Topics(peer PeerID) []Topic {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.topics[peer])
}

// Topic returns a loaded topic of a forum.
func (s *State) Topic(peer PeerID, id int) (Topic, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.topics[peer], func(t Topic) bool { return t.ID == id })
	if i < 0 {
		return Topic{}, false
	}
	return s.topics[peer][i], true
}

// ApplyTopicHistory stores messages of a forum topic loaded with the given
// mode, as ApplyHistory does for a dialog.
func (s *State) ApplyTopicHistory(
	peer PeerID,
	topic int,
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
		if !ok || msg.Peer != peer || msg.TopicKey() != topic {
			continue
		}
		loaded = append(loaded, msg)
	}
	k := threadKey{peer: peer, topic: topic}
	h, ok := s.threads[k]
	if !ok || mode == Around {
		h = &History{Messages: mergeMessages(nil, loaded), AtStart: atStart, AtEnd: atEnd}
		s.threads[k] = h
	} else {
		h.Messages = mergeMessages(h.Messages, loaded)
		switch mode {
		case Older:
			h.AtStart = h.AtStart || atStart
		case Newer:
			h.AtEnd = h.AtEnd || atEnd
		}
	}
	var c Changes
	c.history(peer)
	return c
}

// Thread returns a copy of the loaded history of a forum topic, or of the
// whole dialog for topic 0.
func (s *State) Thread(peer PeerID, topic int) History {
	if topic == 0 {
		return s.History(peer)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.threads[threadKey{peer: peer, topic: topic}]
	if !ok {
		return History{}
	}
	return History{Messages: slices.Clone(h.Messages), AtStart: h.AtStart, AtEnd: h.AtEnd}
}

// addToTopic adds a new message to its topic: the loaded history and the
// topic's top message and unread count. Caller holds mu.
func (s *State) addToTopic(msg Message, c *Changes) {
	topic := msg.TopicKey()
	if h, ok := s.threads[threadKey{peer: msg.Peer, topic: topic}]; ok && h.AtEnd {
		h.Messages = mergeMessages(h.Messages, []Message{msg})
		c.history(msg.Peer)
	}
	topics := s.topics[msg.Peer]
	i := slices.IndexFunc(topics, func(t Topic) bool { return t.ID == topic })
	if i < 0 {
		if msg.TopicID == msg.ID && len(topics) > 0 {
			// A new topic: fetch the list again.
			c.refresh(msg.Peer)
		}
		return
	}
	t := topics[i]
	if msg.ID <= t.TopMessage {
		return
	}
	t.TopMessage = msg.ID
	t.Top = &msg
	switch {
	case msg.Out:
		t.ReadInboxMaxID = msg.ID
		t.UnreadCount = 0
	case msg.ID > t.ReadInboxMaxID:
		t.UnreadCount++
	}
	// The topic with the newest message comes first.
	topics = slices.Delete(topics, i, i+1)
	s.topics[msg.Peer] = slices.Insert(topics, 0, t)
	c.Dialogs = true
}

// readTopicOutbox marks our messages of a topic read up to maxID. Caller
// holds mu.
func (s *State) readTopicOutbox(peer PeerID, topic, maxID int) Changes {
	topics := s.topics[peer]
	i := slices.IndexFunc(topics, func(t Topic) bool { return t.ID == topic })
	if i < 0 || maxID <= topics[i].ReadOutboxMaxID {
		return Changes{}
	}
	topics[i].ReadOutboxMaxID = maxID
	var c Changes
	c.history(peer)
	return c
}

// readTopic marks a topic read up to maxID. Caller holds mu.
func (s *State) readTopic(peer PeerID, topic, maxID int) Changes {
	c := Changes{Dialogs: true}
	// The dialog's unread count sums its topics: fetch it again.
	c.refresh(peer)
	topics := s.topics[peer]
	i := slices.IndexFunc(topics, func(t Topic) bool { return t.ID == topic })
	if i < 0 || maxID <= topics[i].ReadInboxMaxID {
		return c
	}
	t := &topics[i]
	t.ReadInboxMaxID = maxID
	if maxID >= t.TopMessage {
		t.UnreadCount = 0
		return c
	}
	if h, ok := s.threads[threadKey{peer: peer, topic: topic}]; ok && h.AtEnd {
		t.UnreadCount = 0
		for _, m := range h.Messages {
			if !m.Out && m.ID > maxID {
				t.UnreadCount++
			}
		}
	}
	return c
}

// OpenComments returns the comment thread of a channel post: the discussion
// group and the post's copy there, whose replies are the comments. Load
// it with LoadThread.
func (c *Client) OpenComments(ctx context.Context, peer PeerID, id int) (group PeerID, root int, err error) {
	ip, err := c.input(peer)
	if err != nil {
		return PeerID{}, 0, err
	}
	res, err := c.api.MessagesGetDiscussionMessage(ctx, &tg.MessagesGetDiscussionMessageRequest{Peer: ip, MsgID: id})
	if err != nil {
		return PeerID{}, 0, errors.Wrap(err, "messages.getDiscussionMessage")
	}
	c.state.ApplyEntities(res.Users, res.Chats)
	for _, m := range res.Messages {
		if msg, ok := c.state.Convert(m); ok && msg.Peer.Kind == KindChannel {
			return msg.Peer, msg.ID, nil
		}
	}
	return PeerID{}, 0, errors.New("no discussion message")
}

// Convert converts a message with the known peers.
func (s *State) Convert(m tg.MessageClass) (Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.convert(m)
}
