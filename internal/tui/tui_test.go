package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"

	"github.com/gotd/cli/internal/client"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)

// fakeBackend serves a State filled by the test and records calls.
type fakeBackend struct {
	st     *client.State
	notify chan struct{}

	mu    sync.Mutex
	calls []string

	// botInfo is served by LoadBotInfo; answer by PressButton.
	botInfo client.BotInfo
	answer  client.CallbackAnswer
	// topics is served by LoadTopics; thread by LoadThread.
	topics *tg.MessagesForumTopics
	thread []tg.MessageClass
	// commentsGroup and commentsRoot are served by OpenComments.
	commentsGroup client.PeerID
	commentsRoot  int
}

func (f *fakeBackend) record(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeBackend) State() *client.State                             { return f.st }
func (f *fakeBackend) Notify() <-chan struct{}                          { return f.notify }
func (f *fakeBackend) TakeChanges() client.Changes                      { return client.Changes{Dialogs: true} }
func (f *fakeBackend) LoadDialogs(context.Context, time.Duration) error { return nil }
func (f *fakeBackend) LoadFolders(context.Context) error                { return nil }
func (f *fakeBackend) LoadHistory(_ context.Context, p client.PeerID, mode client.HistoryMode, anchor int) error {
	f.record("history " + p.String())
	return nil
}

func (f *fakeBackend) LoadThread(_ context.Context, p client.PeerID, topic int, mode client.HistoryMode, _ int) error {
	f.record(fmt.Sprintf("thread %s %d", p, topic))
	f.st.ApplyTopicHistory(p, topic, f.thread, nil, nil, mode, true, true)
	return nil
}

func (f *fakeBackend) LoadTopics(_ context.Context, p client.PeerID) error {
	f.record("topics " + p.String())
	if f.topics != nil {
		f.st.ApplyTopics(p, f.topics)
	}
	return nil
}

func (f *fakeBackend) OpenComments(_ context.Context, p client.PeerID, id int) (client.PeerID, int, error) {
	f.record(fmt.Sprintf("comments %s %d", p, id))
	return f.commentsGroup, f.commentsRoot, nil
}

func (f *fakeBackend) ReadTopic(_ context.Context, _ client.PeerID, topic, maxID int) error {
	f.record(fmt.Sprintf("read topic %d %d", topic, maxID))
	return nil
}

func (f *fakeBackend) Send(_ context.Context, p client.PeerID, text string, reply int) error {
	f.record("send " + text)
	if reply != 0 {
		f.record(fmt.Sprintf("reply %d", reply))
	}
	return nil
}

func (f *fakeBackend) Edit(_ context.Context, _ client.PeerID, id int, text string) error {
	f.record("edit " + text)
	return nil
}

func (f *fakeBackend) Delete(_ context.Context, _ client.PeerID, ids []int, revoke bool) error {
	if revoke {
		f.record("delete revoke")
	} else {
		f.record("delete")
	}
	return nil
}

func (f *fakeBackend) Forward(context.Context, client.PeerID, []int, client.PeerID) error {
	f.record("forward")
	return nil
}

func (f *fakeBackend) ReadHistory(_ context.Context, _ client.PeerID, maxID int) error {
	f.record("read")
	return nil
}

func (f *fakeBackend) SaveDraft(_ context.Context, _ client.PeerID, text string, _ int) error {
	f.record("draft " + text)
	return nil
}
func (f *fakeBackend) SetTyping(context.Context, client.PeerID) error { return nil }

func (f *fakeBackend) LoadPinned(_ context.Context, p client.PeerID) error {
	f.record("pinned " + p.String())
	return nil
}

func (f *fakeBackend) Pin(_ context.Context, _ client.PeerID, id int, unpin, oneSide bool) error {
	switch {
	case unpin:
		f.record("unpin")
	case oneSide:
		f.record("pin one side")
	default:
		f.record("pin")
	}
	return nil
}

func (f *fakeBackend) SendPoll(_ context.Context, _ client.PeerID, p client.NewPoll, reply int) error {
	f.record(fmt.Sprintf("poll %s %q quiz=%v/%d multiple=%v reply=%d", p.Question, p.Answers, p.Quiz, p.Correct, p.Multiple, reply))
	return nil
}

func (f *fakeBackend) Vote(_ context.Context, _ client.PeerID, id int, _ *client.Poll, answers []int) error {
	f.record(fmt.Sprintf("vote %d %v", id, answers))
	return nil
}

func (f *fakeBackend) ClosePoll(_ context.Context, _ client.PeerID, id int, _ *client.Poll) error {
	f.record(fmt.Sprintf("close poll %d", id))
	return nil
}

func (f *fakeBackend) React(_ context.Context, _ client.PeerID, _ int, emoji string) error {
	f.record("react " + emoji)
	return nil
}

func (f *fakeBackend) Archive(_ context.Context, _ client.PeerID, archived bool) error {
	if archived {
		f.record("archive")
	} else {
		f.record("unarchive")
	}
	return nil
}
func (f *fakeBackend) LoadBotInfo(_ context.Context, p client.PeerID) error {
	f.record("bot info " + p.String())
	f.st.SetBotInfo(p, f.botInfo, nil)
	return nil
}

func (f *fakeBackend) PressButton(_ context.Context, _ client.PeerID, id int, data []byte) (client.CallbackAnswer, error) {
	f.record(fmt.Sprintf("press %d %s", id, data))
	return f.answer, nil
}

func (f *fakeBackend) Search(context.Context, client.PeerID, string) ([]client.SearchResult, error) {
	return nil, nil
}

func (f *fakeBackend) SearchGlobal(context.Context, string) ([]client.SearchResult, error) {
	return nil, nil
}

func msg(id int, peer, from int64, out bool, text string) *tg.Message {
	m := &tg.Message{ID: id, Out: out, PeerID: &tg.PeerUser{UserID: peer}, FromID: &tg.PeerUser{UserID: from}, Date: int(now.Add(time.Duration(id) * time.Minute).Unix()), Message: text}
	m.SetFlags()
	return m
}

const (
	bibaID = 1
	bobaID = 2
)

func newTestModel(t *testing.T) (*Model, *fakeBackend) {
	t.Helper()
	st := client.NewState()
	st.SetSelf(&tg.User{ID: bibaID, FirstName: "Биба"})
	st.ApplyEntities([]tg.UserClass{&tg.User{ID: bobaID, FirstName: "Боба", AccessHash: 1}}, nil)
	st.ApplyDialogs(
		[]tg.DialogClass{&tg.Dialog{Peer: &tg.PeerUser{UserID: bobaID}, TopMessage: 3, ReadInboxMaxID: 2, UnreadCount: 1, ReadOutboxMaxID: 2}},
		[]tg.MessageClass{msg(3, bibaID, bobaID, false, "как дела?")},
		nil, nil, true,
	)
	st.ApplyHistory(client.User(bobaID), []tg.MessageClass{
		msg(1, bibaID, bobaID, false, "привет"),
		msg(2, bobaID, bibaID, true, "**привет**"),
		msg(3, bibaID, bobaID, false, "как дела?"),
	}, nil, nil, client.Around, true, true)

	b := &fakeBackend{st: st, notify: make(chan struct{}, 1)}
	m := New(context.Background(), b, Options{Account: "biba", Now: func() time.Time { return now }})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m.applyChanges(client.Changes{Dialogs: true})
	return m, b
}

// press sends keys and runs the commands they return (one level deep).
func press(m *Model, keys ...tea.KeyPressMsg) {
	for _, k := range keys {
		_, cmd := m.Update(k)
		runCmd(m, cmd)
	}
}

func runCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(100 * time.Millisecond):
		// A timer or a wait for changes: not part of the scenario.
		return
	}
	switch msg := msg.(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			runCmd(m, c)
		}
	case errMsg, doneMsg, loadedMsg, searchMsg, dialogsLoadedMsg, callbackMsg, topicsMsg, commentsMsg:
		_, next := m.Update(msg)
		runCmd(m, next)
	default:
		// Cursor blinks, ticks, quit: not part of the scenario.
	}
}

func kp(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	if c, ok := strings.CutPrefix(s, "ctrl+"); ok {
		r, _ := utf8.DecodeRuneInString(c)
		return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl}
	}
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

func typeText(m *Model, s string) {
	for _, r := range s {
		press(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func screen(m *Model) string {
	return ansi.Strip(m.View().Content)
}

func TestOpenDialogAndSend(t *testing.T) {
	m, b := newTestModel(t)
	s := screen(m)
	require.Contains(t, s, "Боба")
	require.Contains(t, s, "Select a chat")

	press(m, kp("enter"))
	s = screen(m)
	require.Contains(t, s, "как дела?")
	require.Contains(t, s, "You")
	require.Contains(t, b.calls, "read", "the newest message is on screen")

	typeText(m, "отлично")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "send отлично")
	require.Empty(t, m.composer.Value())
}

func TestEditLastWithUp(t *testing.T) {
	m, b := newTestModel(t)
	press(m, kp("enter"), kp("up"))
	require.Equal(t, composeEdit, m.mode)
	require.Equal(t, "**привет**", m.composer.Value())
	require.Contains(t, screen(m), "Editing")

	typeText(m, "!")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "edit **привет**!")
}

func TestDeleteConfirm(t *testing.T) {
	m, b := newTestModel(t)
	press(m, kp("enter"), kp("esc"), kp("d"))
	require.Contains(t, screen(m), "Delete message?")
	press(m, kp("n"))
	require.Nil(t, m.overlay)

	press(m, kp("d"), kp("m"))
	require.Contains(t, b.calls, "delete")
	require.NotContains(t, b.calls, "delete revoke")
}

func TestReplyMode(t *testing.T) {
	m, b := newTestModel(t)
	press(m, kp("enter"), kp("esc"), kp("k"), kp("r"))
	require.Equal(t, composeReply, m.mode)
	require.Contains(t, screen(m), "Reply to")
	typeText(m, "ага")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "send ага")
	require.Equal(t, composeNew, m.mode)
}

func TestDraftSavedOnQuit(t *testing.T) {
	m, b := newTestModel(t)
	press(m, kp("enter"))
	typeText(m, "черновик")
	runCmd(m, m.saveDraft())
	require.Contains(t, b.calls, "draft черновик")
}

func TestNarrowLayout(t *testing.T) {
	m, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 15})
	s := screen(m)
	require.NotContains(t, s, "Select a chat", "only the list in a narrow terminal")
	press(m, kp("enter"))
	s = screen(m)
	require.Contains(t, s, "как дела?")
	for _, line := range strings.Split(s, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(line), 50, line)
	}
}

func TestFilterDialogs(t *testing.T) {
	m, _ := newTestModel(t)
	press(m, kp("/"))
	typeText(m, "zzz")
	require.Empty(t, m.dialogs)
	press(m, kp("esc"))
	require.Len(t, m.dialogs, 1)
}

func TestScreenFitsWindow(t *testing.T) {
	m, _ := newTestModel(t)
	press(m, kp("enter"))
	lines := strings.Split(screen(m), "\n")
	require.Len(t, lines, 20)
	for _, l := range lines {
		require.LessOrEqual(t, ansi.StringWidth(l), 100, l)
	}
}

func TestSpansUTF16(t *testing.T) {
	// "👋" is two UTF-16 units: the bold entity starts after it.
	text := "👋 жирный"
	got := spans(text, []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 3, Length: 6}})
	require.Equal(t, []span{{text: "👋 "}, {text: "жирный", flags: fBold}}, got)
}
