package client

import (
	"slices"

	"github.com/gotd/td/tg"
)

// pinsState is the pinned messages of a dialog.
type pinsState struct {
	// messages are sorted by id.
	messages []Message
	// stale: a message was pinned that we don't have; fetch the list again.
	stale bool
}

func findMessage(msgs []Message, id int) (int, bool) {
	return slices.BinarySearchFunc(msgs, id, func(m Message, id int) int { return m.ID - id })
}

// SetPinned replaces the pinned messages of a dialog, as fetched.
func (s *State) SetPinned(peer PeerID, msgs []tg.MessageClass, users []tg.UserClass, chats []tg.ChatClass) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(users, chats)
	p := &pinsState{}
	for _, raw := range msgs {
		m, ok := s.convert(raw)
		if !ok || m.Peer != peer {
			continue
		}
		m.Pinned = true
		p.messages = append(p.messages, m)
	}
	slices.SortFunc(p.messages, func(a, b Message) int { return a.ID - b.ID })
	p.messages = slices.CompactFunc(p.messages, func(a, b Message) bool { return a.ID == b.ID })
	s.pins[peer] = p
	var c Changes
	c.pins(peer)
	return c
}

// Pinned returns the pinned messages of a dialog, oldest first. ok is
// false when they were not fetched.
func (s *State) Pinned(peer PeerID) (msgs []Message, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pins[peer]
	if !ok {
		return nil, false
	}
	return slices.Clone(p.messages), true
}

// pinMessages applies updatePinnedMessages.
func (s *State) pinMessages(peer PeerID, ids []int, pinned bool) Changes {
	var c Changes
	for _, id := range ids {
		c.Merge(s.updateMessage(peer, id, func(m *Message) { m.Pinned = pinned }))
	}
	p, ok := s.pins[peer]
	if !ok {
		return c
	}
	c.pins(peer)
	for _, id := range ids {
		i, found := findMessage(p.messages, id)
		switch {
		case !pinned && found:
			p.messages = slices.Delete(p.messages, i, i+1)
		case pinned && !found:
			m, ok := s.message(peer, id)
			if !ok {
				p.stale = true
				c.refetchPins(peer)
				continue
			}
			m.Pinned = true
			p.messages = slices.Insert(p.messages, i, m)
		}
	}
	return c
}

// unpinDeleted drops deleted messages from the pinned ones.
func (s *State) unpinDeleted(peer PeerID, ids []int) Changes {
	var c Changes
	p, ok := s.pins[peer]
	if !ok {
		return c
	}
	n := len(p.messages)
	p.messages = slices.DeleteFunc(p.messages, func(m Message) bool { return slices.Contains(ids, m.ID) })
	if len(p.messages) != n {
		c.pins(peer)
	}
	return c
}

// message finds a loaded message of a dialog. Caller holds mu.
func (s *State) message(peer PeerID, id int) (Message, bool) {
	if h, ok := s.histories[peer]; ok {
		if i, found := findMessage(h.Messages, id); found {
			return h.Messages[i], true
		}
	}
	for k, h := range s.threads {
		if i, found := findMessage(h.Messages, id); found && k.peer == peer {
			return h.Messages[i], true
		}
	}
	if ds, ok := s.dialogs[peer]; ok && ds.top != nil && ds.top.ID == id {
		return *ds.top, true
	}
	return Message{}, false
}
