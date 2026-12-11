package client

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
)

const forumID = 30

// forumMsg is a message from Alice in topic of the forum (0: General).
func forumMsg(id, topic, replyTo int, text string) *tg.Message {
	m := &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: forumID}, FromID: &tg.PeerUser{UserID: aliceID}, Date: int(t0.Unix()), Message: text}
	if topic != 0 {
		r := &tg.MessageReplyHeader{ReplyToMsgID: topic, ForumTopic: true}
		if replyTo != 0 {
			r.ReplyToMsgID, r.ReplyToTopID = replyTo, topic
		}
		r.SetFlags()
		m.ReplyTo = r
	}
	return withFlags(m)
}

func newForumState(t *testing.T) *State {
	t.Helper()
	s := newTestState()
	forum := &tg.Channel{ID: forumID, Title: "Forum", Megagroup: true, Forum: true, AccessHash: 55}
	forum.SetFlags()
	s.ApplyEntities(nil, []tg.ChatClass{forum})
	music := &tg.ForumTopic{ID: 3, Title: "Music", TopMessage: 5, ReadInboxMaxID: 5, Peer: &tg.PeerChannel{ChannelID: forumID}}
	music.SetFlags()
	general := &tg.ForumTopic{ID: GeneralTopic, Title: "General", TopMessage: 6, ReadInboxMaxID: 6, Peer: &tg.PeerChannel{ChannelID: forumID}}
	general.SetFlags()
	s.ApplyTopics(Channel(forumID), &tg.MessagesForumTopics{
		Topics:   []tg.ForumTopicClass{general, music},
		Messages: []tg.MessageClass{forumMsg(5, 3, 0, "song"), forumMsg(6, 0, 0, "hi all")},
	})
	return s
}

func TestReplyOfForumTopic(t *testing.T) {
	s := newTestState()
	m, ok := s.convert(forumMsg(5, 3, 0, "in topic"))
	require.True(t, ok)
	require.Zero(t, m.ReplyTo, "the topic's first message is not a reply")
	require.Equal(t, 3, m.TopicID)

	m, _ = s.convert(forumMsg(6, 3, 5, "reply in topic"))
	require.Equal(t, 5, m.ReplyTo)
	require.Equal(t, 3, m.TopicID)

	m, _ = s.convert(forumMsg(7, 0, 0, "general"))
	require.Zero(t, m.TopicID)
	require.Equal(t, GeneralTopic, m.TopicKey())

	create := &tg.MessageService{ID: 3, PeerID: &tg.PeerChannel{ChannelID: forumID}, Action: &tg.MessageActionTopicCreate{Title: "Music"}}
	m, _ = s.convert(create)
	require.Equal(t, 3, m.TopicID, "a topic starts with its first message")
}

func TestTopicHistoryAndUpdates(t *testing.T) {
	s := newForumState(t)
	peer := Channel(forumID)
	require.Equal(t, []string{"General", "Music"}, topicTitles(s.Topics(peer)))

	s.ApplyTopicHistory(peer, 3, []tg.MessageClass{forumMsg(5, 3, 0, "song"), forumMsg(6, 0, 0, "general")}, nil, nil, Around, true, true)
	h := s.Thread(peer, 3)
	require.Len(t, h.Messages, 1, "another topic's message is left out")

	// A new message of the topic joins its history and raises it.
	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: forumMsg(7, 3, 5, "nice")}}, nil, nil, t0)
	require.True(t, c.HasHistory(peer))
	require.Len(t, s.Thread(peer, 3).Messages, 2)
	require.Empty(t, s.Thread(peer, GeneralTopic).Messages)
	topics := s.Topics(peer)
	require.Equal(t, []string{"Music", "General"}, topicTitles(topics))
	require.Equal(t, 1, topics[0].UnreadCount)
	require.Equal(t, 7, topics[0].TopMessage)

	m, ok := s.Message(peer, 7)
	require.True(t, ok)
	require.Equal(t, "nice", m.Text)

	// Reading the topic clears it and refetches the dialog's count.
	c = s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateReadChannelDiscussionInbox{ChannelID: forumID, TopMsgID: 3, ReadMaxID: 7}}, nil, nil, t0)
	require.Equal(t, []PeerID{peer}, c.Refresh)
	music, _ := s.Topic(peer, 3)
	require.Zero(t, music.UnreadCount)

	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateReadChannelDiscussionOutbox{ChannelID: forumID, TopMsgID: 3, ReadMaxID: 7}}, nil, nil, t0)
	music, _ = s.Topic(peer, 3)
	require.Equal(t, 7, music.ReadOutboxMaxID)

	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDeleteChannelMessages{ChannelID: forumID, Messages: []int{7}}}, nil, nil, t0)
	require.Len(t, s.Thread(peer, 3).Messages, 1)
}

func topicTitles(topics []Topic) []string {
	var out []string
	for _, t := range topics {
		out = append(out, t.Title)
	}
	return out
}

func TestReplyThreadsOutsideForum(t *testing.T) {
	s := newTestState()
	group := Channel(chanID)
	reply := func(id, to, top int) *tg.Message {
		r := &tg.MessageReplyHeader{ReplyToMsgID: to, ReplyToTopID: top}
		r.SetFlags()
		return withFlags(&tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: chanID}, ReplyTo: r, Date: int(t0.Unix())})
	}

	m, _ := s.convert(reply(5, 3, 0))
	require.Equal(t, 3, m.ReplyTo)
	require.Equal(t, 3, m.TopicID, "a reply starts the thread of its message")
	m, _ = s.convert(reply(6, 5, 3))
	require.Equal(t, 5, m.ReplyTo)
	require.Equal(t, 3, m.TopicID)

	dm, _ := s.convert(withFlags(&tg.Message{ID: 7, PeerID: &tg.PeerUser{UserID: aliceID}, ReplyTo: reply(0, 2, 0).ReplyTo}))
	require.Zero(t, dm.TopicID, "private chats have no threads")

	s.ApplyTopicHistory(group, 3, []tg.MessageClass{reply(5, 3, 0)}, nil, nil, Around, true, true)
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: reply(6, 5, 3)}}, nil, nil, t0)
	require.Len(t, s.Thread(group, 3).Messages, 2)

	post := withFlags(&tg.Message{ID: 9, Post: true, PeerID: &tg.PeerChannel{ChannelID: chanID}})
	post.SetReplies(tg.MessageReplies{Comments: true, Replies: 2, ChannelID: 40, MaxID: 12, ReadMaxID: 11})
	m, _ = s.convert(post)
	require.Equal(t, &Comments{Group: Channel(40), Count: 2, MaxID: 12, ReadMaxID: 11}, m.Comments)
	require.True(t, m.Comments.Unread())
}

func TestPolls(t *testing.T) {
	s := newTestState()
	peer := Channel(chanID)
	results := func(min bool, voters ...int) tg.PollResults {
		r := tg.PollResults{Min: min}
		for i, n := range voters {
			v := tg.PollAnswerVoters{Option: []byte{byte('0' + i)}, Chosen: !min && i == 1, Correct: i == 1}
			v.SetVoters(n)
			v.SetFlags()
			r.Results = append(r.Results, v)
		}
		r.SetTotalVoters(1)
		r.SetFlags()
		return r
	}
	poll := tg.Poll{ID: 77, Question: tg.TextWithEntities{Text: "2+2?"}, Quiz: true}
	for i, a := range []string{"3", "4"} {
		poll.Answers = append(poll.Answers, &tg.PollAnswer{Text: tg.TextWithEntities{Text: a}, Option: []byte{byte('0' + i)}})
	}
	msg := withFlags(&tg.Message{ID: 5, PeerID: &tg.PeerChannel{ChannelID: chanID}, Date: int(t0.Unix()),
		Media: &tg.MessageMediaPoll{Poll: poll, Results: results(false, 0, 0)}})
	s.ApplyHistory(peer, []tg.MessageClass{msg}, nil, nil, Around, true, true)

	m, ok := s.Message(peer, 5)
	require.True(t, ok)
	require.Equal(t, "poll: 2+2?", m.Media)
	require.Equal(t, []PollAnswer{{Text: "3", Option: []byte("0")}, {Text: "4", Option: []byte("1"), Chosen: true, Correct: true}}, m.Poll.Answers)
	require.True(t, m.Poll.Voted())

	// Someone else votes: min results keep our choice; the update names no
	// message, so the poll is found by id.
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateMessagePoll{PollID: 77, Results: results(true, 1, 1)}}, nil, nil, t0)
	m, _ = s.Message(peer, 5)
	require.Equal(t, 1, m.Poll.Answers[0].Voters)
	require.True(t, m.Poll.Answers[1].Chosen)

	closed := poll
	closed.Closed = true
	u := &tg.UpdateMessagePoll{PollID: 77, Results: results(false, 1, 2)}
	u.SetPeer(&tg.PeerChannel{ChannelID: chanID})
	u.SetMsgID(5)
	u.SetPoll(closed)
	s.ApplyUpdates([]tg.UpdateClass{u}, nil, nil, t0)
	m, _ = s.Message(peer, 5)
	require.True(t, m.Poll.Closed)
	require.Equal(t, 2, m.Poll.Answers[1].Voters)
}
