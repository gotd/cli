package client

import (
	"github.com/gotd/td/tg"
)

// Placeholders of reactions that are not plain emoji.
const (
	customReaction = "◆"
	paidReaction   = "★"
)

// reactionsOf converts the reactions of a message.
func reactionsOf(r tg.MessageReactions) []Reaction {
	if len(r.Results) == 0 {
		return nil
	}
	out := make([]Reaction, 0, len(r.Results))
	for _, rc := range r.Results {
		re := Reaction{Count: rc.Count, Chosen: rc.ChosenOrder != 0}
		switch v := rc.Reaction.(type) {
		case *tg.ReactionEmoji:
			re.Emoji = v.Emoticon
		case *tg.ReactionCustomEmoji:
			re.Emoji = customReaction
		case *tg.ReactionPaid:
			re.Emoji = paidReaction
		default:
			continue
		}
		out = append(out, re)
	}
	return out
}

// Chosen returns our reaction to the message, empty if none.
func (m *Message) Chosen() string {
	for _, r := range m.Reactions {
		if r.Chosen {
			return r.Emoji
		}
	}
	return ""
}

// messageReactions applies updateMessageReactions.
func (s *State) messageReactions(peer PeerID, id int, r tg.MessageReactions) Changes {
	reactions := reactionsOf(r)
	return s.updateMessage(peer, id, func(m *Message) { m.Reactions = reactions })
}

// updateMessage changes a message wherever the state keeps it: history,
// dialog top, pinned.
func (s *State) updateMessage(peer PeerID, id int, f func(m *Message)) Changes {
	var c Changes
	if ds, ok := s.dialogs[peer]; ok && ds.top != nil && ds.top.ID == id {
		top := *ds.top
		f(&top)
		ds.top = &top
		c.Dialogs = true
	}
	if h, ok := s.histories[peer]; ok {
		if i, found := findMessage(h.Messages, id); found {
			f(&h.Messages[i])
			c.history(peer)
		}
	}
	s.eachThread(peer, func(h *History) {
		if i, found := findMessage(h.Messages, id); found {
			f(&h.Messages[i])
			c.history(peer)
		}
	})
	if p, ok := s.pins[peer]; ok {
		if i, found := findMessage(p.messages, id); found {
			f(&p.messages[i])
			c.pins(peer)
		}
	}
	return c
}
