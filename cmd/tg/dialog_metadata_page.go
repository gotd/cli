package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/go-faster/errors"
	"github.com/spf13/cobra"

	"github.com/gotd/td/telegram/message/peer"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"
)

const (
	dialogCursorUnavailable  = "cursor_unavailable"
	dialogCursorStalled      = "cursor_not_advanced"
	dialogTimeBudget         = "time_budget"
	dialogComplete           = "complete"
	dialogPartial            = "partial"
	dialogUserCachePrefix    = "users_"
	dialogOutputLimit        = "output_limit"
	dialogUnsupported        = "unsupported_dialog"
	dialogOverlap            = "dialog_overlap"
	dialogMaxRows            = 1000
	defaultDialogScanTimeout = 3 * time.Second
)

type dialogMetadata struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
}

// dialogPageCursor is server-side state. Its peer must not be sent to a caller.
type dialogPageCursor struct {
	folder int
	id     int
	date   int
	peer   tg.InputPeerClass
}

type dialogMetadataPage struct {
	Dialogs     []dialogMetadata
	Next        *dialogPageCursor
	End         bool
	Partial     string
	Unsupported int
}

func fetchDialogMetadataPage(ctx context.Context, api *tg.Client, folder, limit int, cursor *dialogPageCursor) (dialogMetadataPage, error) {
	if (folder != 0 && folder != 1) || limit < 1 || limit > 100 {
		return dialogMetadataPage{}, errors.New("invalid dialog folder or page size")
	}
	req := &tg.MessagesGetDialogsRequest{Limit: limit, ExcludePinned: true, OffsetPeer: &tg.InputPeerEmpty{}}
	req.SetFolderID(folder)
	if cursor != nil {
		if cursor.folder != folder || cursor.peer == nil {
			return dialogMetadataPage{}, errors.New("invalid dialog cursor for folder")
		}
		req.OffsetID, req.OffsetDate, req.OffsetPeer = cursor.id, cursor.date, cursor.peer
	}
	reply, err := api.MessagesGetDialogs(ctx, req)
	if err != nil {
		return dialogMetadataPage{}, errors.Wrap(err, "messages.getDialogs")
	}

	switch result := reply.(type) {
	case *tg.MessagesDialogs:
		return metadataPage(folder, result.Dialogs, nil, peer.Entities{}, true, cursor), nil
	case *tg.MessagesDialogsSlice:
		return metadataPage(folder, result.Dialogs, result.Messages, peer.EntitiesFromResult(result), len(result.Dialogs) == 0, cursor), nil
	default:
		return dialogMetadataPage{Partial: "unexpected_reply"}, nil
	}
}

func archiveDialogMarker(folder int, row tg.DialogClass) bool {
	marker, ok := row.(*tg.DialogFolder)
	return ok && folder == 0 && marker.Folder.ID == 1
}

func metadataPage(
	folder int, rows []tg.DialogClass, messages []tg.MessageClass, entities peer.Entities,
	terminal bool, cursor *dialogPageCursor,
) dialogMetadataPage {
	out := dialogMetadataPage{}
	var last *tg.Dialog
	for _, row := range rows {
		if archiveDialogMarker(folder, row) {
			continue
		}
		dialog, ok := row.(*tg.Dialog)
		if !ok {
			out.Unsupported++
			continue
		}
		if dialog.Pinned {
			out.Partial = "unexpected_reply"
			return out
		}
		last = dialog
		key, ok := metadataPeer(dialog.Peer)
		if !ok {
			out.Unsupported++
			continue
		}
		out.Dialogs = append(out.Dialogs, key)
	}
	out.End = terminal
	if terminal {
		return out
	}
	out.Next = metadataPageOffset(folder, last, messages, entities)
	if out.Next == nil {
		out.Partial = dialogCursorUnavailable
	} else if cursor != nil && out.Next.id == cursor.id && out.Next.date == cursor.date &&
		sameDialogOffset(out.Next.peer, cursor.peer) {
		return dialogMetadataPage{Partial: dialogCursorStalled, Unsupported: out.Unsupported}
	}
	return out
}

func metadataPageOffset(
	folder int, last *tg.Dialog, messages []tg.MessageClass, entities peer.Entities,
) *dialogPageCursor {
	if last == nil {
		return nil
	}
	key, ok := metadataPeer(last.Peer)
	if !ok {
		return nil
	}
	for _, msg := range messages {
		top, ok := msg.(tg.NotEmptyMessage)
		if !ok || top.GetID() != last.TopMessage || top.GetDate() <= 0 {
			continue
		}
		messageKey, ok := metadataPeer(top.GetPeerID())
		if !ok || messageKey != key {
			continue
		}
		return &dialogPageCursor{folder: folder, id: top.GetID(), date: top.GetDate(), peer: entities.OffsetPeer(last.Peer)}
	}
	return nil
}

func sameDialogOffset(a, b tg.InputPeerClass) bool {
	var first, second dialogs.DialogKey
	return first.FromInputPeer(a) == nil && second.FromInputPeer(b) == nil && first == second
}

func metadataPeer(p tg.PeerClass) (dialogMetadata, bool) {
	switch p := p.(type) {
	case *tg.PeerUser:
		return dialogMetadata{kindUser, p.UserID}, p.UserID > 0
	case *tg.PeerChat:
		return dialogMetadata{peerChat, p.ChatID}, p.ChatID > 0
	case *tg.PeerChannel:
		return dialogMetadata{peerChannel, p.ChannelID}, p.ChannelID > 0
	default:
		return dialogMetadata{}, false
	}
}

type dialogMetadataScan struct {
	Dialogs     []dialogMetadata `json:"dialogs"`
	Status      string           `json:"status"`
	Reason      string           `json:"reason,omitempty"`
	Warnings    []string         `json:"warnings,omitempty"`
	Unsupported int              `json:"unsupported"`
	Next        string           `json:"next,omitempty"`
}

type dialogCursorKey struct {
	id, date int
	peer     dialogs.DialogKey
}

// dialogResume carries only the ordering key. Telegram does not use the
// access hash to order dialogs; it is deliberately absent from this wire type.
type dialogResume struct {
	Account string         `json:"account"`
	Folder  int            `json:"folder"`
	ID      int            `json:"id"`
	Date    int            `json:"date"`
	Peer    dialogMetadata `json:"peer"`
}

func (r dialogResume) start() bool {
	return r.ID == 0 && r.Date == 0 && r.Peer == (dialogMetadata{})
}

func (r dialogResume) offset(ctx context.Context, cache peers.Storage) (*dialogPageCursor, error) {
	if r.start() {
		return nil, nil
	}
	var input tg.InputPeerClass = &tg.InputPeerChat{ChatID: r.Peer.ID}
	if r.Peer.Type != peerChat {
		hash, err := cachedDialogHash(ctx, cache, r.Peer)
		if err != nil {
			return nil, err
		}
		input = &tg.InputPeerUser{UserID: r.Peer.ID, AccessHash: hash}
		if r.Peer.Type == peerChannel {
			input = &tg.InputPeerChannel{ChannelID: r.Peer.ID, AccessHash: hash}
		}
	}
	return &dialogPageCursor{folder: r.Folder, id: r.ID, date: r.Date, peer: input}, nil
}

func dialogCacheKey(metadata dialogMetadata) peers.Key {
	prefix := dialogUserCachePrefix
	if metadata.Type == peerChannel {
		prefix = "channel_"
	}
	return peers.Key{Prefix: prefix, ID: metadata.ID}
}

func cachedDialogHash(ctx context.Context, cache peers.Storage, metadata dialogMetadata) (int64, error) {
	value, found, err := cache.Find(ctx, dialogCacheKey(metadata))
	if err != nil {
		return 0, errors.Wrap(err, "read dialog cursor peer cache")
	}
	if !found || value.AccessHash == 0 {
		return 0, errors.New("dialog cursor peer missing from the account cache")
	}
	return value.AccessHash, nil
}

func parseDialogResume(value, account string, folder int) (*dialogResume, error) {
	if len(value) > 1024 {
		return nil, errors.New("dialog resume state too long")
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, errors.Wrap(err, "decode dialog resume state")
	}
	var state dialogResume
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, errors.Wrap(err, "parse dialog resume state")
	}
	if state.Account != account || state.Folder != folder {
		return nil, errors.New("dialog resume belongs to a different account or folder")
	}
	canonical, err := json.Marshal(state)
	if err != nil {
		return nil, errors.Wrap(err, "encode dialog resume state")
	}
	if base64.RawURLEncoding.EncodeToString(canonical) != value {
		return nil, errors.New("noncanonical dialog resume state")
	}
	if !state.start() && (state.Peer.ID <= 0 || state.ID <= 0 || state.Date <= 0 ||
		state.ID >= 1<<31 || state.Date >= 1<<31 ||
		(state.Peer.Type != kindUser && state.Peer.Type != peerChat && state.Peer.Type != peerChannel)) {
		return nil, errors.New("invalid dialog resume offset")
	}
	return &state, nil
}

func encodeDialogResume(account string, folder int, cursor *dialogPageCursor) string {
	r := dialogResume{Account: account, Folder: folder}
	if cursor != nil {
		r.ID, r.Date = cursor.id, cursor.date
		switch p := cursor.peer.(type) {
		case *tg.InputPeerUser:
			r.Peer = dialogMetadata{kindUser, p.UserID}
		case *tg.InputPeerChat:
			r.Peer = dialogMetadata{peerChat, p.ChatID}
		case *tg.InputPeerChannel:
			r.Peer = dialogMetadata{peerChannel, p.ChannelID}
		default:
			return ""
		}
	}
	data, _ := json.Marshal(r)
	return base64.RawURLEncoding.EncodeToString(data)
}

func (out dialogMetadataScan) MarshalText(w io.Writer) error {
	if _, err := fmt.Fprintf(w, "Dialog metadata: %s (%d dialogs)\n", out.Status, len(out.Dialogs)); err != nil {
		return err
	}
	for _, row := range out.Dialogs {
		if _, err := fmt.Fprintf(w, "%s:%d\n", row.Type, row.ID); err != nil {
			return err
		}
	}
	if out.Reason != "" {
		if _, err := fmt.Fprintln(w, "Stop:", out.Reason); err != nil {
			return err
		}
	}
	for _, warning := range out.Warnings {
		if _, err := fmt.Fprintln(w, "Warning:", warning); err != nil {
			return err
		}
	}
	if out.Next != "" {
		_, err := fmt.Fprintln(w, "Resume:", out.Next)
		return err
	}
	return nil
}

type dialogScan struct {
	out     dialogMetadataScan
	seen    map[dialogMetadata]bool
	visited map[dialogCursorKey]bool
	cursor  *dialogPageCursor
}

func (scan *dialogScan) warn(warning string) {
	for _, known := range scan.out.Warnings {
		if warning == known {
			return
		}
	}
	scan.out.Warnings = append(scan.out.Warnings, warning)
}

func (scan *dialogScan) add(row dialogMetadata) {
	if scan.seen[row] {
		scan.warn(dialogOverlap)
		return
	}
	scan.seen[row] = true
	scan.out.Dialogs = append(scan.out.Dialogs, row)
}

func (scan *dialogScan) addPinned(ctx context.Context, api *tg.Client, folder int) error {
	pinned, err := api.MessagesGetPinnedDialogs(ctx, folder)
	if err != nil {
		return errors.Wrap(err, "messages.getPinnedDialogs")
	}
	for _, row := range pinned.Dialogs {
		if archiveDialogMarker(folder, row) {
			continue
		}
		if dialog, ok := row.(*tg.Dialog); ok {
			if key, ok := metadataPeer(dialog.Peer); ok {
				scan.add(key)
				continue
			}
		}
		scan.out.Unsupported++
		scan.warn(dialogUnsupported)
	}
	return nil
}

func (scan *dialogScan) accept(page dialogMetadataPage) string {
	if page.Next != nil {
		key := dialogCursorKey{id: page.Next.id, date: page.Next.date}
		if key.peer.FromInputPeer(page.Next.peer) != nil {
			return dialogCursorUnavailable
		}
		if scan.visited[key] {
			return dialogCursorStalled
		}
		scan.visited[key] = true
	}
	for _, row := range page.Dialogs {
		scan.add(row)
	}
	scan.out.Unsupported += page.Unsupported
	if page.Unsupported != 0 {
		scan.warn(dialogUnsupported)
	}
	return page.Partial
}

func cacheDialogCursor(ctx context.Context, cache peers.Storage, cursor *dialogPageCursor) error {
	if cursor == nil {
		return nil
	}
	var key dialogMetadata
	var hash int64
	switch input := cursor.peer.(type) {
	case *tg.InputPeerChat:
		return nil
	case *tg.InputPeerUser:
		key, hash = dialogMetadata{kindUser, input.UserID}, input.AccessHash
	case *tg.InputPeerChannel:
		key, hash = dialogMetadata{peerChannel, input.ChannelID}, input.AccessHash
	default:
		return errors.New("unsupported dialog cursor peer")
	}
	if hash == 0 {
		_, err := cachedDialogHash(ctx, cache, key)
		return err
	}
	if err := cache.Save(ctx, dialogCacheKey(key), peers.Value{AccessHash: hash}); err != nil {
		return errors.Wrap(err, "save dialog cursor peer")
	}
	return nil
}

func (scan *dialogScan) pause(ctx context.Context, cache peers.Storage, account string, folder int, reason string) dialogMetadataScan {
	scan.out.Reason = reason
	// A completed page's peer must be stored even when the RPC deadline elapsed.
	if err := cacheDialogCursor(context.WithoutCancel(ctx), cache, scan.cursor); err != nil {
		scan.warn(dialogCursorUnavailable)
		return scan.out
	}
	scan.out.Next = encodeDialogResume(account, folder, scan.cursor)
	return scan.out
}

func scanDialogMetadata(
	ctx context.Context, api *tg.Client, cache peers.Storage, folder int, account string, resume *dialogResume,
) dialogMetadataScan {
	scan := dialogScan{
		out:  dialogMetadataScan{Dialogs: []dialogMetadata{}, Status: dialogPartial},
		seen: map[dialogMetadata]bool{}, visited: map[dialogCursorKey]bool{},
	}
	if resume != nil {
		var err error
		scan.cursor, err = resume.offset(ctx, cache)
		if err != nil {
			scan.out.Reason = dialogCursorUnavailable
			return scan.out
		}
	} else if err := scan.addPinned(ctx, api, folder); err != nil {
		scan.out.Reason = dialogScanFailure(ctx, err)
		return scan.out
	}
	for ctx.Err() == nil {
		page, err := fetchDialogMetadataPage(ctx, api, folder, 100, scan.cursor)
		if err != nil {
			scan.out.Reason = dialogScanFailure(ctx, err)
			if scan.out.Reason == dialogTimeBudget {
				return scan.pause(ctx, cache, account, folder, dialogTimeBudget)
			}
			return scan.out
		}
		if len(scan.out.Dialogs)+len(page.Dialogs) > dialogMaxRows {
			return scan.pause(ctx, cache, account, folder, dialogOutputLimit)
		}
		if reason := scan.accept(page); reason != "" {
			scan.out.Reason = reason
			return scan.out
		}
		if page.End {
			if len(scan.out.Warnings) == 0 {
				scan.out.Status = dialogComplete
			} else {
				scan.out.Reason = "source_end"
			}
			return scan.out
		}
		scan.cursor = page.Next
	}
	return scan.pause(ctx, cache, account, folder, dialogTimeBudget)
}

func dialogScanFailure(ctx context.Context, err error) string {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return dialogTimeBudget
	}
	return "source_error"
}

func (a *app) newChatsMetadataCmd() *cobra.Command {
	var folder, resume string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "metadata",
		Short: "List bounded dialog metadata without message previews",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.accountFlag == allAccounts {
				return errors.New("dialog metadata requires one account")
			}
			if a.debugInvoker {
				return errors.New("dialog metadata does not support raw RPC logging")
			}
			if folder != "ordinary" && folder != "archive" {
				return errors.New("specify ordinary or archive")
			}
			if timeout <= 0 {
				return errors.New("dialog scan timeout must be positive")
			}
			folderID := 0
			if folder == "archive" {
				folderID = 1
			}
			labels, err := a.selectedLabels()
			if err != nil {
				return err
			}
			var state *dialogResume
			if resume != "" {
				state, err = parseDialogResume(resume, labels[0], folderID)
				if err != nil {
					return err
				}
			}
			return a.run(cmd.Context(), runParams{auth: authUser}, func(ctx context.Context, api *tg.Client) error {
				manager, err := a.manager(api)
				if err != nil {
					return errors.Wrap(err, "initialize dialog metadata peer cache")
				}
				scanCtx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()
				return a.printer.Emit(scanDialogMetadata(scanCtx, api, manager.store, folderID, labels[0], state))
			})
		},
	}
	cmd.Flags().StringVar(&folder, "folder", "", "ordinary or archive")
	cmd.Flags().StringVar(&resume, "resume", "", "server-side ordering state from the preceding metadata scan")
	cmd.Flags().DurationVar(&timeout, "timeout", defaultDialogScanTimeout, "time budget for the dialog scan")
	return cmd
}
