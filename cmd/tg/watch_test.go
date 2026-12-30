package main

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

func pushNewMessage(t *testing.T, d tg.UpdateDispatcher, peerID int64, id int) {
	t.Helper()
	upd := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{
		Message: &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: peerID}, Message: "hi"},
	}}}
	if err := d.Handle(context.Background(), upd); err != nil {
		t.Error(err)
	}
}

func TestMessageStreamArm(t *testing.T) {
	var (
		mu  sync.Mutex
		got []int
	)
	s := &messageStream{onEvent: func(ev watchEvent) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, ev.Message.ID)
	}}
	d := tg.NewUpdateDispatcher()
	s.register(d) // registered before any update is dispatched

	pushNewMessage(t, d, 7, 1) // dropped: not armed yet
	s.arm(peerRef{Type: peerUser, ID: 7})
	pushNewMessage(t, d, 7, 2)
	pushNewMessage(t, d, 8, 3) // dropped: other peer
	s.arm(peerRef{})
	pushNewMessage(t, d, 8, 4)

	if len(got) != 2 || got[0] != 2 || got[1] != 4 {
		t.Errorf("delivered %v, want [2 4]", got)
	}
}

func TestMessageStreamConcurrentArm(t *testing.T) {
	// Updates are dispatched from the client's goroutines while the command
	// arms the stream; with -race this fails if the two are not synchronized.
	s := &messageStream{onEvent: func(watchEvent) {}}
	d := tg.NewUpdateDispatcher()
	s.register(d)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			pushNewMessage(t, d, 7, i)
		}
	}()
	s.arm(peerRef{Type: peerUser, ID: 7})
	wg.Wait()
}

func TestMessageStreamPeerKind(t *testing.T) {
	ctx := context.Background()
	a := &app{configPath: filepath.Join(t.TempDir(), "tg.yaml"), active: &accountState{label: "test"}}
	api, mock := newTestAPI(t)
	m, err := a.manager(api)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.store.Save(ctx, peers.Key{Prefix: "chats_", ID: 42}, peers.Value{}); err != nil {
		t.Fatal(err)
	}
	mock.Expect().ThenResult(&tg.MessagesChats{Chats: []tg.ChatClass{
		&tg.Chat{ID: 42, Title: "Group", Photo: &tg.ChatPhotoEmpty{}},
	}})
	filter, err := a.resolveFilterFor(ctx, api, a.active, []string{"id:42"})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	s := &messageStream{onEvent: func(ev watchEvent) { got = append(got, ev.Peer.Type) }}
	d := tg.NewUpdateDispatcher()
	s.register(d)
	s.arm(filter)
	err = d.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateNewMessage{Message: &tg.Message{PeerID: &tg.PeerUser{UserID: 42}}},
		&tg.UpdateNewChannelMessage{Message: &tg.Message{PeerID: &tg.PeerChannel{ChannelID: 42}}},
		&tg.UpdateNewMessage{Message: &tg.Message{PeerID: &tg.PeerChat{ChatID: 42}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != peerChat {
		t.Errorf("delivered %v, want only chat", got)
	}
}
