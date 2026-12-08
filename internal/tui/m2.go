package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gotd/cli/internal/client"
)

// reactions offered by the picker: the default set of Telegram.
var reactions = []struct{ emoji, name string }{ //nolint:gochecknoglobals // constant table
	{"👍", "thumbs up"},
	{"👎", "thumbs down"},
	{"❤", "heart"},
	{"🔥", "fire"},
	{"🥰", "love"},
	{"👏", "clap"},
	{"😁", "grin"},
	{"🤔", "thinking"},
	{"🤯", "mind blown"},
	{"😱", "scream"},
	{"🎉", "party"},
	{"🙏", "pray"},
	{"👌", "ok"},
	{"😢", "cry"},
	{"😍", "heart eyes"},
}

// pinned returns the pinned messages of the open dialog, newest first.
func (m *Model) pinned() []client.Message {
	msgs, _ := m.st.Pinned(m.peer)
	out := make([]client.Message, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- {
		out = append(out, msgs[i])
	}
	return out
}

// loadPinned fetches the pinned messages of a dialog unless known.
func (m *Model) loadPinned(peer client.PeerID) tea.Cmd {
	if _, ok := m.st.Pinned(peer); ok {
		return nil
	}
	return m.run(func(ctx context.Context) error { return m.b.LoadPinned(ctx, peer) }, "")
}

// pinnedBar is the line under the chat header with the pinned message
// shown, as tdesktop's pinned bar: "P" jumps to it and moves to the next
// older one.
func (m *Model) pinnedBar(width int) (string, bool) {
	pins := m.pinned()
	if len(pins) == 0 {
		return "", false
	}
	i := m.pinIdx % len(pins)
	label := "Pinned"
	if len(pins) > 1 {
		label = fmt.Sprintf("Pinned %d/%d", i+1, len(pins))
	}
	line := m.th.Gutter.Render("📌 "+label) + "  " + m.th.Faint.Render(preview(&pins[i]))
	return truncate(line, width), true
}

// jumpPinned jumps to the pinned message shown in the bar and shows the
// next older one.
func (m *Model) jumpPinned() tea.Cmd {
	pins := m.pinned()
	if len(pins) == 0 {
		m.setStatus("no pinned messages", false)
		return nil
	}
	i := m.pinIdx % len(pins)
	m.pinIdx = (i + 1) % len(pins)
	return m.jump(pins[i].ID)
}

// togglePin unpins the selected message, or asks how to pin it.
func (m *Model) togglePin() tea.Cmd {
	msg, ok := m.selected()
	if !ok || msg.IsService() {
		return nil
	}
	peer := m.peer
	if msg.Pinned {
		return m.run(func(ctx context.Context) error {
			return m.b.Pin(ctx, peer, msg.ID, true, false)
		}, "unpinned")
	}
	m.overlay = newPinOverlay(m, msg)
	return nil
}

// newPinOverlay asks before pinning: in private chats for both sides or
// only for us, as tdesktop's PinMessageBox.
func newPinOverlay(m *Model, msg client.Message) *choiceOverlay {
	peer := m.peer
	pin := func(oneSide bool) func(m *Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			return m.run(func(ctx context.Context) error {
				return m.b.Pin(ctx, peer, msg.ID, false, oneSide)
			}, "pinned")
		}
	}
	c := &choiceOverlay{title: "Pin message?", msg: msg}
	if peer.Kind == client.KindUser && peer != m.st.Self() {
		c.choices = []choice{{"y", "for both", pin(false)}, {"m", "only for me", pin(true)}}
	} else {
		c.choices = []choice{{"y", "pin", pin(false)}}
	}
	return c
}

// newReactionPicker picks a reaction to the selected message; picking our
// current one takes it back.
func newReactionPicker(m *Model, msg client.Message) *listOverlay {
	peer, chosen := m.peer, msg.Chosen()
	items := make([]listItem, 0, len(reactions))
	for _, r := range reactions {
		hint := r.name
		emoji := r.emoji
		if emoji == chosen {
			hint += " (remove)"
			emoji = ""
		}
		items = append(items, listItem{title: r.emoji, hint: hint, action: func(m *Model) tea.Cmd {
			return m.run(func(ctx context.Context) error {
				return m.b.React(ctx, peer, msg.ID, emoji)
			}, "")
		}})
	}
	return newListOverlay("React", items)
}

// reactionsLine renders the reactions of a message, ours highlighted.
func (m *Model) reactionsLine(msg *client.Message) string {
	parts := make([]string, 0, len(msg.Reactions))
	for _, r := range msg.Reactions {
		s := fmt.Sprintf("%s %d", r.Emoji, r.Count)
		if r.Chosen {
			parts = append(parts, m.th.Gutter.Render(s))
		} else {
			parts = append(parts, m.th.Faint.Render(s))
		}
	}
	return strings.Join(parts, "  ")
}

// toggleArchive moves a dialog to the archive or back.
func (m *Model) toggleArchive(peer client.PeerID) tea.Cmd {
	d, ok := m.st.Dialog(peer)
	if !ok {
		return nil
	}
	archived := d.FolderID != client.ArchiveFolderID
	status := "archived"
	if !archived {
		status = "unarchived"
	}
	return m.run(func(ctx context.Context) error {
		return m.b.Archive(ctx, peer, archived)
	}, status)
}
