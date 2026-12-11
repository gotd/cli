package e2e

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

// lastPoll returns the newest message of a history with a poll.
func lastPoll(h client.History) (client.Message, bool) {
	for i := len(h.Messages) - 1; i >= 0; i-- {
		if h.Messages[i].Poll != nil {
			return h.Messages[i], true
		}
	}
	return client.Message{}, false
}

func TestPolls(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	biba.know(t, bobaPhone, "Боба")

	gr := biba.createChannel(t, "Обсуждение", true, boba.user)
	group := client.Channel(gr.ID)
	boba.eventually(t, "the group", func() bool {
		_, ok := boba.State().Dialog(group)
		return ok
	})
	for _, a := range []*account{biba, boba} {
		require.NoError(t, a.LoadHistory(a.ctx(t), group, client.Around, 0))
	}

	require.NoError(t, biba.SendPoll(biba.ctx(t), group, client.NewPoll{
		Question: "Куда идём?", Answers: []string{"Кино", "Парк", "Домой"}, Multiple: true,
	}, 0))

	var poll client.Message
	boba.eventually(t, "the poll", func() bool {
		var ok bool
		poll, ok = lastPoll(boba.State().History(group))
		return ok
	})
	require.Equal(t, "Куда идём?", poll.Poll.Question)
	require.True(t, poll.Poll.Multiple)
	require.Len(t, poll.Poll.Answers, 3)

	require.NoError(t, boba.Vote(boba.ctx(t), group, poll.ID, poll.Poll, []int{0, 1}))
	got, _ := lastPoll(boba.State().History(group))
	require.True(t, got.Poll.Answers[0].Chosen)
	require.True(t, got.Poll.Answers[1].Chosen)
	require.Equal(t, 1, got.Poll.Total)

	// Biba sees the votes pushed, without her choice.
	biba.eventually(t, "the votes", func() bool {
		p, ok := lastPoll(biba.State().History(group))
		return ok && p.Poll.Total == 1
	})
	mine, _ := lastPoll(biba.State().History(group))
	require.Equal(t, 1, mine.Poll.Answers[1].Voters)
	require.False(t, mine.Poll.Voted())

	require.NoError(t, biba.ClosePoll(biba.ctx(t), group, mine.ID, mine.Poll))
	boba.eventually(t, "the poll closed", func() bool {
		p, ok := lastPoll(boba.State().History(group))
		return ok && p.Poll.Closed
	})
	require.Error(t, boba.Vote(boba.ctx(t), group, poll.ID, poll.Poll, nil))
}
