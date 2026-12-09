package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

func TestPinsReactionsArchive(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	bobaID := biba.know(t, bobaPhone, "Боба")
	bibaID := boba.know(t, bibaPhone, "Биба")

	require.NoError(t, boba.Send(boba.ctx(t), bibaID, "m1", 0))
	require.NoError(t, boba.Send(boba.ctx(t), bibaID, "m2", 0))
	for _, a := range []*account{biba, boba} {
		require.NoError(t, a.LoadDialogs(a.ctx(t), 0))
	}
	require.NoError(t, biba.LoadHistory(biba.ctx(t), bobaID, client.Around, 0))
	require.NoError(t, boba.LoadHistory(boba.ctx(t), bibaID, client.Around, 0))
	require.NoError(t, biba.LoadPinned(biba.ctx(t), bobaID))
	require.NoError(t, boba.LoadPinned(boba.ctx(t), bibaID))

	h := biba.State().History(bobaID)
	require.Len(t, h.Messages, 2)
	m1, m2 := h.Messages[0], h.Messages[1]

	// Pinned for both.
	require.NoError(t, biba.Pin(biba.ctx(t), bobaID, m1.ID, false, false))
	pinnedTexts := func(a *account, peer client.PeerID) []string {
		pins, _ := a.State().Pinned(peer)
		var out []string
		for _, p := range pins {
			out = append(out, p.Text)
		}
		return out
	}
	biba.eventually(t, "own pin", func() bool { return len(pinnedTexts(biba, bobaID)) == 1 })
	boba.eventually(t, "peer's pin", func() bool {
		m, _ := boba.State().Message(bibaID, boba.State().History(bibaID).Messages[0].ID)
		return len(pinnedTexts(boba, bibaID)) == 1 && m.Pinned
	})

	// Pinned only for Biba.
	require.NoError(t, biba.Pin(biba.ctx(t), bobaID, m2.ID, false, true))
	biba.eventually(t, "one-side pin", func() bool { return len(pinnedTexts(biba, bobaID)) == 2 })

	// A reaction reaches the other side, ours marked as chosen.
	require.NoError(t, biba.React(biba.ctx(t), bobaID, m2.ID, "👍"))
	biba.eventually(t, "own reaction", func() bool {
		m, _ := biba.State().Message(bobaID, m2.ID)
		return m.Chosen() == "👍"
	})
	boba.eventually(t, "peer's reaction", func() bool {
		h := boba.State().History(bibaID)
		r := h.Messages[len(h.Messages)-1].Reactions
		return len(r) == 1 && r[0].Emoji == "👍" && r[0].Count == 1 && !r[0].Chosen
	})
	require.Equal(t, []string{"m1"}, pinnedTexts(boba, bibaID), "the one-side pin stays Biba's")

	// Taken back.
	require.NoError(t, biba.React(biba.ctx(t), bobaID, m2.ID, ""))
	boba.eventually(t, "reaction removed", func() bool {
		h := boba.State().History(bibaID)
		return len(h.Messages[len(h.Messages)-1].Reactions) == 0
	})

	// Unpin for both.
	require.NoError(t, biba.Pin(biba.ctx(t), bobaID, m1.ID, true, false))
	boba.eventually(t, "unpin", func() bool { return len(pinnedTexts(boba, bibaID)) == 0 })

	// Archive.
	require.NoError(t, biba.Archive(biba.ctx(t), bobaID, true))
	biba.eventually(t, "archived", func() bool {
		d, ok := biba.State().Dialog(bobaID)
		return ok && d.FolderID == client.ArchiveFolderID
	})
	folders := biba.State().Folders()
	archive := folders[len(folders)-1]
	require.True(t, archive.Archive)
	require.Len(t, biba.State().Dialogs(&archive, time.Now()), 1)

	// A fresh client finds it in the archive.
	fresh := client.New(context.Background(), biba.api, client.NewState(), nil)
	require.NoError(t, fresh.Init(biba.ctx(t)))
	require.NoError(t, fresh.LoadDialogs(biba.ctx(t), 0))
	d, ok := fresh.State().Dialog(bobaID)
	require.True(t, ok)
	require.Equal(t, client.ArchiveFolderID, d.FolderID)

	// A new message brings it back, as in Telegram.
	require.NoError(t, boba.Send(boba.ctx(t), bibaID, "ты где?", 0))
	biba.eventually(t, "unarchived", func() bool {
		d, ok := biba.State().Dialog(bobaID)
		return ok && d.FolderID == 0
	})
}
