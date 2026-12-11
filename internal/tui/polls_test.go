package tui

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"

	"github.com/gotd/cli/internal/client"
)

func TestPolls(t *testing.T) {
	m, b := newTestModel(t)
	group := &tg.Channel{ID: groupID, AccessHash: 9, Title: "Обсуждение", Megagroup: true}
	group.SetFlags()
	poll := tg.Poll{ID: 70, Question: tg.TextWithEntities{Text: "Куда идём?"}}
	for i, a := range []string{"Кино", "Парк"} {
		poll.Answers = append(poll.Answers, &tg.PollAnswer{Text: tg.TextWithEntities{Text: a}, Option: []byte{byte('0' + i)}})
	}
	results := func(chosen bool, voters ...int) tg.PollResults {
		r := tg.PollResults{}
		for i, n := range voters {
			v := tg.PollAnswerVoters{Option: []byte{byte('0' + i)}, Chosen: chosen && i == 1}
			v.SetVoters(n)
			v.SetFlags()
			r.Results = append(r.Results, v)
		}
		r.SetTotalVoters(voters[0] + voters[1])
		r.SetFlags()
		return r
	}
	msg := &tg.Message{ID: 5, Out: true, PeerID: &tg.PeerChannel{ChannelID: groupID}, FromID: &tg.PeerUser{UserID: bibaID},
		Date: int(now.Add(time.Hour).Unix()), Media: &tg.MessageMediaPoll{Poll: poll, Results: results(false, 1, 0)}}
	msg.SetFlags()
	b.st.ApplyDialogs(
		[]tg.DialogClass{&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: groupID}, TopMessage: 5}},
		[]tg.MessageClass{msg}, nil, []tg.ChatClass{group}, true,
	)
	b.st.ApplyHistory(client.Channel(groupID), []tg.MessageClass{msg}, nil, nil, client.Around, true, true)
	m.applyChanges(client.Changes{Dialogs: true})
	m.cursor = 0

	press(m, kp("enter"), kp("esc"))
	s := screen(m)
	require.Contains(t, s, "📊 Куда идём?")
	require.Contains(t, s, "○ Кино")
	require.NotContains(t, s, "%", "no results before voting")
	require.Contains(t, s, "1 vote  v")

	press(m, kp("v"))
	require.Contains(t, screen(m), "Stop poll")
	require.NotContains(t, screen(m), "Retract vote")
	press(m, kp("down"), kp("enter"))
	require.Contains(t, b.calls, "vote 5 [1]")

	u := &tg.UpdateMessagePoll{PollID: 70, Results: results(true, 1, 1)}
	b.st.ApplyUpdates([]tg.UpdateClass{u}, nil, nil, now)
	m.applyChanges(client.Changes{History: []client.PeerID{client.Channel(groupID)}})
	s = screen(m)
	require.Contains(t, s, "●  50%")
	require.Contains(t, s, "2 votes")

	press(m, kp("v"), kp("down"), kp("down"))
	require.Contains(t, screen(m), "Retract vote")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "vote 5 []")
	press(m, kp("v"), kp("down"), kp("down"), kp("down"), kp("enter"))
	require.Contains(t, b.calls, "close poll 5")

	// A new quiz from the palette.
	press(m, kp("ctrl+k"))
	typeText(m, "New poll")
	press(m, kp("enter"))
	typeText(m, "2+2?")
	press(m, kp("enter"))
	typeText(m, "3")
	press(m, kp("ctrl+s"))
	require.Contains(t, screen(m), "at least two answers")
	press(m, kp("enter"))
	typeText(m, "* 4")
	press(m, kp("ctrl+s"))
	require.Contains(t, b.calls, `poll 2+2? ["3" "4"] quiz=true/1 multiple=false reply=0`)
}
