package main

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotd/cli/internal/peercache"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

func TestDialogMetadataPageArchiveProgress(t *testing.T) {
	target := &tg.PeerUser{UserID: 42}
	api := newFuncAPI(t, func(request bin.Encoder) (bin.Encoder, error) {
		req := request.(*tg.MessagesGetDialogsRequest)
		folder, set := req.GetFolderID()
		if !set || folder != 1 || req.Limit != 10 {
			t.Fatalf("unexpected folder or page size: %v", req)
		}
		if req.OffsetID == 7 {
			if req.OffsetDate != 100 || !sameDialogOffset(req.OffsetPeer, &tg.InputPeerUser{UserID: 42}) {
				t.Fatalf("unexpected cursor: %v", req)
			}
			return &tg.MessagesDialogsSlice{}, nil
		}
		return &tg.MessagesDialogsSlice{
			Dialogs:  []tg.DialogClass{&tg.Dialog{Peer: target, TopMessage: 7}},
			Messages: []tg.MessageClass{&tg.Message{PeerID: target, ID: 7, Date: 100, Message: "must not be returned"}},
		}, nil
	})
	first, err := fetchDialogMetadataPage(context.Background(), api, 1, 10, nil)
	if err != nil || first.End || first.Partial != "" || first.Next == nil ||
		len(first.Dialogs) != 1 || first.Dialogs[0] != (dialogMetadata{"user", 42}) {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	end, err := fetchDialogMetadataPage(context.Background(), api, 1, 10, first.Next)
	if err != nil || !end.End || end.Next != nil || end.Partial != "" {
		t.Fatalf("last page: %+v, %v", end, err)
	}
}

func TestDialogMetadataPageRefusesRepeatedCursor(t *testing.T) {
	target := &tg.PeerChat{ChatID: 42}
	api := newFuncAPI(t, func(bin.Encoder) (bin.Encoder, error) {
		return &tg.MessagesDialogsSlice{
			Dialogs:  []tg.DialogClass{&tg.Dialog{Peer: target, TopMessage: 7}},
			Messages: []tg.MessageClass{&tg.Message{PeerID: target, ID: 7, Date: 100}},
		}, nil
	})
	cursor := &dialogPageCursor{folder: 0, id: 7, date: 100, peer: &tg.InputPeerChat{ChatID: 42}}
	page, err := fetchDialogMetadataPage(context.Background(), api, 0, 10, cursor)
	if err != nil || page.End || page.Next != nil || page.Partial != "cursor_not_advanced" || len(page.Dialogs) != 0 {
		t.Fatalf("repeated page: %+v, %v", page, err)
	}
}

func TestDialogMetadataScanRejectsCursorCycle(t *testing.T) {
	target := &tg.PeerUser{UserID: 42}
	api := newFuncAPI(t, func(request bin.Encoder) (bin.Encoder, error) {
		if _, ok := request.(*tg.MessagesGetPinnedDialogsRequest); ok {
			return &tg.MessagesPeerDialogs{}, nil
		}
		id := 7
		if request.(*tg.MessagesGetDialogsRequest).OffsetID == 7 {
			id = 6
		}
		return &tg.MessagesDialogsSlice{
			Dialogs:  []tg.DialogClass{&tg.Dialog{Peer: target, TopMessage: id}},
			Messages: []tg.MessageClass{&tg.Message{PeerID: target, ID: id, Date: 100}},
		}, nil
	})
	result := scanDialogMetadata(context.Background(), api, nil, 1, "fixture", nil)
	if result.Status != "partial" || result.Reason != "cursor_not_advanced" || len(result.Dialogs) != 1 {
		t.Fatalf("cycled scan: %+v", result)
	}
}

func TestDialogMetadataScanContinuesPastTwentyPages(t *testing.T) {
	requests := 0
	api := newFuncAPI(t, func(request bin.Encoder) (bin.Encoder, error) {
		if _, ok := request.(*tg.MessagesGetPinnedDialogsRequest); ok {
			return &tg.MessagesPeerDialogs{}, nil
		}
		req := request.(*tg.MessagesGetDialogsRequest)
		if req.OffsetID != requests || !req.ExcludePinned {
			t.Fatalf("unexpected request at page %d: %+v", requests, req)
		}
		if requests == 24 {
			return &tg.MessagesDialogsSlice{}, nil
		}
		requests++
		p := &tg.PeerUser{UserID: int64(requests)}
		return &tg.MessagesDialogsSlice{
			Dialogs:  []tg.DialogClass{&tg.Dialog{Peer: p, TopMessage: requests}},
			Messages: []tg.MessageClass{&tg.Message{PeerID: p, ID: requests, Date: 100}},
		}, nil
	})
	result := scanDialogMetadata(context.Background(), api, nil, 1, "fixture", nil)
	if result.Status != "complete" || len(result.Dialogs) != 24 {
		t.Fatalf("long scan: %+v", result)
	}
}

func TestDialogMetadataScanArchiveMarkerAndPinned(t *testing.T) {
	marker := &tg.DialogFolder{Folder: tg.Folder{ID: 1}, Peer: &tg.PeerUser{UserID: 99}}
	pinned := &tg.Dialog{Peer: &tg.PeerUser{UserID: 42}, Pinned: true, TopMessage: 999}
	first := &tg.Dialog{Peer: &tg.PeerUser{UserID: 43}, TopMessage: 7}
	last := &tg.Dialog{Peer: &tg.PeerUser{UserID: 44}}
	api := newFuncAPI(t, func(request bin.Encoder) (bin.Encoder, error) {
		switch req := request.(type) {
		case *tg.MessagesGetPinnedDialogsRequest:
			return &tg.MessagesPeerDialogs{Dialogs: []tg.DialogClass{marker, pinned}}, nil
		case *tg.MessagesGetDialogsRequest:
			if !req.ExcludePinned {
				t.Fatal("pinned entries must not drive the offset")
			}
			if req.OffsetID == 0 {
				return &tg.MessagesDialogsSlice{
					Dialogs:  []tg.DialogClass{first, marker},
					Messages: []tg.MessageClass{&tg.Message{PeerID: first.Peer, ID: 7, Date: 100}},
				}, nil
			}
			if req.OffsetID != 7 {
				t.Fatalf("incorrect offset: %d", req.OffsetID)
			}
			return &tg.MessagesDialogs{Dialogs: []tg.DialogClass{last, marker}}, nil
		default:
			t.Fatalf("unexpected request: %T", request)
			return nil, nil
		}
	})
	result := scanDialogMetadata(context.Background(), api, nil, 0, "fixture", nil)
	if result.Status != "complete" || result.Unsupported != 0 || len(result.Dialogs) != 3 {
		t.Fatalf("ordinary scan: %+v", result)
	}
}

func TestDialogMetadataScanResumesAfterTimeBudget(t *testing.T) {
	first := &tg.PeerUser{UserID: 42}
	later := &tg.PeerUser{UserID: 43}
	cacheFile := filepath.Join(t.TempDir(), "peer-cache.json")
	cache, err := peercache.Open(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	phase := 0
	pins := 0
	api := newFuncAPI(t, func(request bin.Encoder) (bin.Encoder, error) {
		if _, ok := request.(*tg.MessagesGetPinnedDialogsRequest); ok {
			pins++
			return &tg.MessagesPeerDialogs{}, nil
		}
		req := request.(*tg.MessagesGetDialogsRequest)
		if req.OffsetID == 0 && phase == 0 {
			return &tg.MessagesDialogsSlice{
				Dialogs:  []tg.DialogClass{&tg.Dialog{Peer: first, TopMessage: 7}},
				Messages: []tg.MessageClass{&tg.Message{PeerID: first, ID: 7, Date: 100}},
				Users:    []tg.UserClass{&tg.User{ID: first.UserID, AccessHash: 456789}},
			}, nil
		}
		offset, valid := req.OffsetPeer.(*tg.InputPeerUser)
		if req.OffsetID != 7 || req.OffsetDate != 100 || !valid || offset.UserID != 42 || offset.AccessHash != 456789 {
			t.Fatal("resume did not reuse cursor and cached hash")
		}
		if phase == 0 {
			return nil, context.DeadlineExceeded
		}
		return &tg.MessagesDialogs{Dialogs: []tg.DialogClass{&tg.Dialog{Peer: later}}}, nil
	})
	one := scanDialogMetadata(context.Background(), api, cache, 1, "fixture", nil)
	if one.Reason != "time_budget" || one.Next == "" || len(one.Dialogs) != 1 {
		t.Fatalf("first scan: %+v", one)
	}
	if _, err := parseDialogResume(one.Next, "wrong", 1); err == nil {
		t.Fatal("foreign account accepted")
	}
	if _, err := parseDialogResume(one.Next, "fixture", 0); err == nil {
		t.Fatal("foreign folder accepted")
	}
	state, err := parseDialogResume(one.Next, "fixture", 1)
	if err != nil {
		t.Fatal(err)
	}
	phase++
	cache, err = peercache.Open(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	two := scanDialogMetadata(context.Background(), api, cache, 1, "fixture", state)
	if pins != 1 || two.Status != "complete" || two.Next != "" || len(two.Dialogs) != 1 || two.Dialogs[0].ID != 43 {
		t.Fatalf("second scan: %+v, pinned requests: %d", two, pins)
	}
}

func TestDialogMetadataResumeChannelCache(t *testing.T) {
	ctx := context.Background()
	cache, err := peercache.Open(filepath.Join(t.TempDir(), "peer-cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := &dialogResume{Account: "fixture", Folder: 1, ID: 7, Date: 100, Peer: dialogMetadata{peerChannel, 42}}
	calls := 0
	api := newFuncAPI(t, func(request bin.Encoder) (bin.Encoder, error) {
		calls++
		offset, ok := request.(*tg.MessagesGetDialogsRequest).OffsetPeer.(*tg.InputPeerChannel)
		if !ok || offset.ChannelID != 42 || offset.AccessHash != 456789 {
			t.Fatal("channel cursor did not use the typed cache entry")
		}
		return &tg.MessagesDialogsSlice{}, nil
	})
	// A user's entry with the same numeric ID must not satisfy a channel lookup.
	if err := cache.Save(ctx, dialogCacheKey(dialogMetadata{kindUser, 42}), peers.Value{AccessHash: 987654}); err != nil {
		t.Fatal(err)
	}
	missing := scanDialogMetadata(ctx, api, cache, 1, "fixture", state)
	if missing.Reason != dialogCursorUnavailable || missing.Next != "" || calls != 0 {
		t.Fatal("missing channel cache entry reached Telegram")
	}
	if err := cache.Save(ctx, dialogCacheKey(state.Peer), peers.Value{AccessHash: 456789}); err != nil {
		t.Fatal(err)
	}
	complete := scanDialogMetadata(ctx, api, cache, 1, "fixture", state)
	if complete.Status != dialogComplete || calls != 1 {
		t.Fatal("cached channel continuation did not finish")
	}
}

func TestDialogMetadataTextKeepsWarningSeparateFromStop(t *testing.T) {
	out := dialogMetadataScan{
		Status: "partial", Reason: dialogTimeBudget, Warnings: []string{dialogOverlap, dialogUnsupported},
		Dialogs: []dialogMetadata{{kindUser, 42}}, Next: "fixture-resume",
	}
	var text strings.Builder
	if err := out.MarshalText(&text); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"user:42\n", "Stop: time_budget\n", "Warning: dialog_overlap\n",
		"Warning: unsupported_dialog\n", "Resume: fixture-resume\n"} {
		if !strings.Contains(text.String(), line) {
			t.Errorf("missing line %q", line)
		}
	}
}

func TestDialogMetadataResumeEncodingOmitsAccessHash(t *testing.T) {
	value := encodeDialogResume("fixture", 0, &dialogPageCursor{
		id: 7, date: 100, peer: &tg.InputPeerUser{UserID: 42, AccessHash: 456789},
	})
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || strings.Contains(string(decoded), "456789") {
		t.Fatal("resume encoding included cache credentials")
	}
}
