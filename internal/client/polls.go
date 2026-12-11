package client

import (
	"bytes"
	"context"

	"github.com/go-faster/errors"

	"github.com/gotd/td/tg"
)

// Poll is the poll of a message.
type Poll struct {
	ID       int64
	Question string
	Answers  []PollAnswer
	Closed   bool
	Multiple bool // several answers per voter
	Quiz     bool // one answer is correct
	Public   bool // voters are visible
	// Total is the number of voters.
	Total int
	// Solution explains a quiz, once answered.
	Solution string
}

// PollAnswer is one answer of a poll with its results.
type PollAnswer struct {
	Text   string
	Option []byte
	Voters int
	Chosen bool // we chose it
	// Correct marks the answer of a quiz, once answered.
	Correct bool
}

// Voted reports whether we answered the poll.
func (p *Poll) Voted() bool {
	for _, a := range p.Answers {
		if a.Chosen {
			return true
		}
	}
	return false
}

// NewPoll is a poll to send.
type NewPoll struct {
	Question string
	Answers  []string
	Multiple bool
	Public   bool
	// Quiz makes Correct the right answer.
	Quiz    bool
	Correct int
}

func pollOf(m *tg.MessageMediaPoll) *Poll {
	p := &Poll{
		ID: m.Poll.ID, Question: m.Poll.Question.Text, Closed: m.Poll.Closed,
		Multiple: m.Poll.MultipleChoice, Quiz: m.Poll.Quiz, Public: m.Poll.PublicVoters,
	}
	for _, a := range m.Poll.Answers {
		if a, ok := a.(*tg.PollAnswer); ok {
			p.Answers = append(p.Answers, PollAnswer{Text: a.Text.Text, Option: a.Option})
		}
	}
	p.applyResults(m.Results)
	return p
}

// applyResults sets the results of the answers. Min results, which
// Telegram sends to others than the voter, keep our choice.
func (p *Poll) applyResults(r tg.PollResults) {
	if total, ok := r.GetTotalVoters(); ok {
		p.Total = total
	}
	if s, ok := r.GetSolution(); ok {
		p.Solution = s
	}
	for _, v := range r.Results {
		for i := range p.Answers {
			a := &p.Answers[i]
			if !bytes.Equal(a.Option, v.Option) {
				continue
			}
			if n, ok := v.GetVoters(); ok {
				a.Voters = n
			}
			if !r.Min {
				a.Chosen, a.Correct = v.Chosen, v.Correct
			}
		}
	}
}

// messagePoll applies updateMessagePoll to the messages with the poll.
func (s *State) messagePoll(u *tg.UpdateMessagePoll) Changes {
	apply := func(m *Message) {
		if m.Poll == nil || m.Poll.ID != u.PollID {
			return
		}
		p := *m.Poll
		p.Answers = append([]PollAnswer(nil), p.Answers...)
		if poll, ok := u.GetPoll(); ok {
			p.Closed = poll.Closed
		}
		p.applyResults(u.Results)
		m.Poll = &p
	}
	if peer, ok := u.GetPeer(); ok {
		if id, ok := u.GetMsgID(); ok {
			return s.updateMessage(PeerIDOf(peer), id, apply)
		}
	}
	// No message named: find the poll in what we have loaded.
	var c Changes
	for peer, h := range s.histories {
		for _, m := range h.Messages {
			if m.Poll != nil && m.Poll.ID == u.PollID {
				c.Merge(s.updateMessage(peer, m.ID, apply))
			}
		}
	}
	return c
}

// SendPoll sends a poll, replying to replyTo if not 0.
func (c *Client) SendPoll(ctx context.Context, peer PeerID, p NewPoll, replyTo int) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	poll := tg.Poll{
		Question:       tg.TextWithEntities{Text: p.Question},
		MultipleChoice: p.Multiple && !p.Quiz,
		Quiz:           p.Quiz,
		PublicVoters:   p.Public,
	}
	for i, a := range p.Answers {
		poll.Answers = append(poll.Answers, &tg.PollAnswer{Text: tg.TextWithEntities{Text: a}, Option: []byte{byte('0' + i)}})
	}
	poll.SetFlags()
	media := &tg.InputMediaPoll{Poll: poll}
	if p.Quiz {
		media.SetCorrectAnswers([]int{p.Correct})
	}
	media.SetFlags()
	req := &tg.MessagesSendMediaRequest{Peer: ip, Media: media, RandomID: randomID(), ClearDraft: true}
	if replyTo != 0 {
		req.SetReplyTo(&tg.InputReplyToMessage{ReplyToMsgID: replyTo})
	}
	r, err := c.api.MessagesSendMedia(ctx, req)
	if err != nil {
		return errors.Wrap(err, "messages.sendMedia")
	}
	c.applyUpdates(r)
	return nil
}

// Vote answers the poll of a message with the given answers (indexes);
// none retracts our vote.
func (c *Client) Vote(ctx context.Context, peer PeerID, id int, poll *Poll, answers []int) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	options := [][]byte{}
	for _, i := range answers {
		if i < 0 || i >= len(poll.Answers) {
			return errors.Errorf("no answer %d", i)
		}
		options = append(options, poll.Answers[i].Option)
	}
	r, err := c.api.MessagesSendVote(ctx, &tg.MessagesSendVoteRequest{Peer: ip, MsgID: id, Options: options})
	if err != nil {
		return errors.Wrap(err, "messages.sendVote")
	}
	c.applyUpdates(r)
	return nil
}

// ClosePoll stops the poll of our message.
func (c *Client) ClosePoll(ctx context.Context, peer PeerID, id int, p *Poll) error {
	ip, err := c.input(peer)
	if err != nil {
		return err
	}
	poll := tg.Poll{ID: p.ID, Closed: true, Question: tg.TextWithEntities{Text: p.Question}}
	for _, a := range p.Answers {
		poll.Answers = append(poll.Answers, &tg.PollAnswer{Text: tg.TextWithEntities{Text: a.Text}, Option: a.Option})
	}
	poll.SetFlags()
	req := &tg.MessagesEditMessageRequest{Peer: ip, ID: id}
	req.SetMedia(&tg.InputMediaPoll{Poll: poll})
	r, err := c.api.MessagesEditMessage(ctx, req)
	if err != nil {
		return errors.Wrap(err, "messages.editMessage")
	}
	c.applyUpdates(r)
	return nil
}
