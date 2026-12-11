// Package tui is the interactive Telegram client: a Bubble Tea program over
// the state of internal/client.
package tui

import (
	"context"
	"time"

	"github.com/gotd/cli/internal/client"
)

// Backend is what the UI needs from the client. *client.Client implements
// it; tests use a fake over a real client.State.
type Backend interface {
	State() *client.State
	Notify() <-chan struct{}
	TakeChanges() client.Changes

	LoadDialogs(ctx context.Context, pause time.Duration) error
	LoadFolders(ctx context.Context) error
	LoadHistory(ctx context.Context, peer client.PeerID, mode client.HistoryMode, anchor int) error
	LoadThread(ctx context.Context, peer client.PeerID, topic int, mode client.HistoryMode, anchor int) error
	LoadTopics(ctx context.Context, peer client.PeerID) error
	ReadTopic(ctx context.Context, peer client.PeerID, topic, maxID int) error
	OpenComments(ctx context.Context, peer client.PeerID, id int) (group client.PeerID, root int, err error)
	SendPoll(ctx context.Context, peer client.PeerID, p client.NewPoll, replyTo int) error
	Vote(ctx context.Context, peer client.PeerID, id int, poll *client.Poll, answers []int) error
	ClosePoll(ctx context.Context, peer client.PeerID, id int, poll *client.Poll) error
	Send(ctx context.Context, peer client.PeerID, text string, replyTo int) error
	Edit(ctx context.Context, peer client.PeerID, id int, text string) error
	Delete(ctx context.Context, peer client.PeerID, ids []int, revoke bool) error
	Forward(ctx context.Context, from client.PeerID, ids []int, to client.PeerID) error
	ReadHistory(ctx context.Context, peer client.PeerID, maxID int) error
	SaveDraft(ctx context.Context, peer client.PeerID, text string, replyTo int) error
	SetTyping(ctx context.Context, peer client.PeerID) error
	Search(ctx context.Context, peer client.PeerID, q string) ([]client.SearchResult, error)
	SearchGlobal(ctx context.Context, q string) ([]client.SearchResult, error)
	LoadPinned(ctx context.Context, peer client.PeerID) error
	Pin(ctx context.Context, peer client.PeerID, id int, unpin, oneSide bool) error
	React(ctx context.Context, peer client.PeerID, id int, emoji string) error
	Archive(ctx context.Context, peer client.PeerID, archived bool) error
	LoadBotInfo(ctx context.Context, peer client.PeerID) error
	PressButton(ctx context.Context, peer client.PeerID, id int, data []byte) (client.CallbackAnswer, error)
}

var _ Backend = (*client.Client)(nil)
