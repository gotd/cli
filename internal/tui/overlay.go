package tui

import (
	"context"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gotd/cli/internal/client"
)

// overlay is a box over the screen that takes the keys while open.
type overlay interface {
	update(m *Model, msg tea.Msg) tea.Cmd
	view(m *Model) string
}

func overlayWidth(m *Model) int {
	return min(max(m.w*2/3, 40), m.w-4, 100)
}

func overlayRows(m *Model) int {
	return max(m.h/2, 5)
}

// helpOverlay lists the keys.
type helpOverlay struct{}

func (h *helpOverlay) update(m *Model, msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.overlay = nil
	}
	return nil
}

func (h *helpOverlay) view(m *Model) string {
	var b strings.Builder
	b.WriteString(m.th.Bold.Render("Keys"))
	for _, k := range keyHelp() {
		b.WriteString("\n")
		b.WriteString(pad(m.th.Gutter.Render(k[0]), 24))
		b.WriteString(k[1])
	}
	return m.th.Overlay.Render(b.String())
}

// choice is an answer of a choiceOverlay.
type choice struct {
	key, label string
	action     func(m *Model) tea.Cmd
}

// choiceOverlay asks a question about a message: delete, pin.
type choiceOverlay struct {
	title   string
	msg     client.Message
	choices []choice
}

func (c *choiceOverlay) update(m *Model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	s := k.String()
	switch s {
	case "n", keyEsc, "q":
		m.overlay = nil
		return nil
	case keyEnter:
		s = c.choices[0].key
	}
	for _, ch := range c.choices {
		if ch.key == s {
			m.overlay = nil
			return ch.action(m)
		}
	}
	return nil
}

func (c *choiceOverlay) view(m *Model) string {
	w := overlayWidth(m) - 4
	text := m.th.Bold.Render(c.title) + "\n" + truncate(m.th.Faint.Render(preview(&c.msg)), w) + "\n\n"
	for _, ch := range c.choices {
		text += m.th.Gutter.Render(ch.key) + " " + ch.label + "   "
	}
	text += m.th.Gutter.Render("n") + " cancel"
	return m.th.Overlay.Render(text)
}

// newDeleteOverlay asks before deleting a message. In private chats and
// basic groups it may be deleted for everyone or only for us; in channels
// and supergroups only for everyone.
func newDeleteOverlay(m *Model, msg client.Message) *choiceOverlay {
	peer := m.peer
	del := func(revoke bool) func(m *Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			return m.run(func(ctx context.Context) error {
				return m.b.Delete(ctx, peer, []int{msg.ID}, revoke)
			}, "deleted")
		}
	}
	c := &choiceOverlay{title: "Delete message?", msg: msg}
	if peer.Kind != client.KindChannel && peer != m.st.Self() {
		c.choices = []choice{{"y", "for everyone", del(true)}, {"m", "only for me", del(false)}}
	} else {
		c.choices = []choice{{"y", "delete", del(true)}}
	}
	return c
}

// listItem is an entry of a list overlay.
type listItem struct {
	title  string
	hint   string
	action func(m *Model) tea.Cmd
}

// listOverlay is a filterable list: the command palette and the dialog
// picker.
type listOverlay struct {
	title  string
	input  textinput.Model
	items  []listItem
	shown  []int
	cursor int
}

func newListOverlay(title string, items []listItem) *listOverlay {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = "type to filter"
	in.Focus()
	l := &listOverlay{title: title, input: in, items: items}
	l.filter()
	return l
}

func (l *listOverlay) filter() {
	q := strings.ToLower(strings.TrimSpace(l.input.Value()))
	l.shown = l.shown[:0]
	for i, it := range l.items {
		if q == "" || strings.Contains(strings.ToLower(it.title), q) || strings.Contains(strings.ToLower(it.hint), q) {
			l.shown = append(l.shown, i)
		}
	}
	l.cursor = min(l.cursor, max(len(l.shown)-1, 0))
}

func (l *listOverlay) update(m *Model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case keyEsc, keyCtrlC:
			m.overlay = nil
			return nil
		case keyUp, keyCtrlP:
			l.cursor = max(l.cursor-1, 0)
			return nil
		case keyDown, keyCtrlN, keyTab:
			l.cursor = min(l.cursor+1, max(len(l.shown)-1, 0))
			return nil
		case keyEnter:
			m.overlay = nil
			if l.cursor < len(l.shown) {
				return l.items[l.shown[l.cursor]].action(m)
			}
			return nil
		}
	}
	var cmd tea.Cmd
	l.input, cmd = l.input.Update(msg)
	l.filter()
	return cmd
}

func (l *listOverlay) view(m *Model) string {
	w := overlayWidth(m) - 4
	l.input.SetWidth(w - 2)
	rows := overlayRows(m) - 3
	var b strings.Builder
	b.WriteString(m.th.Bold.Render(l.title))
	b.WriteString("\n")
	b.WriteString(l.input.View())
	top := max(l.cursor-rows+1, 0)
	for i := top; i < len(l.shown) && i < top+rows; i++ {
		it := l.items[l.shown[i]]
		line := it.title
		if it.hint != "" {
			gap := w - lipgloss.Width(it.title) - lipgloss.Width(it.hint)
			if gap > 1 {
				line += strings.Repeat(" ", gap) + m.th.Faint.Render(it.hint)
			}
		}
		line = pad(truncate(line, w), w)
		if i == l.cursor {
			line = m.th.Selected.Render(line)
		}
		b.WriteString("\n")
		b.WriteString(line)
	}
	if len(l.shown) == 0 {
		b.WriteString("\n" + m.th.Faint.Render("nothing found"))
	}
	return m.th.Overlay.Width(w + 4).Render(b.String())
}

// newTopicPicker lists the topics of the open forum, those with the newest
// message first, then the whole history.
func newTopicPicker(m *Model) *listOverlay {
	var items []listItem
	for _, t := range m.st.Topics(m.peer) {
		var hints []string
		if t.Closed {
			hints = append(hints, "closed")
		}
		if t.UnreadCount > 0 {
			hints = append(hints, strconv.Itoa(t.UnreadCount)+" unread")
		}
		id := t.ID
		items = append(items, listItem{title: t.Title, hint: strings.Join(hints, ", "), action: func(m *Model) tea.Cmd {
			return m.openTopic(id)
		}})
	}
	items = append(items, listItem{title: "All messages", action: func(m *Model) tea.Cmd {
		return m.openTopic(0)
	}})
	return newListOverlay("Topics", items)
}

func newPalette(m *Model) *listOverlay {
	items := []listItem{
		{title: "Switch topic", action: func(m *Model) tea.Cmd {
			if p, ok := m.st.Peer(m.peer); !ok || !p.Forum {
				return nil
			}
			return m.loadTopics(m.peer)
		}},
		{title: "New poll", action: func(m *Model) tea.Cmd {
			if m.peer.IsZero() {
				return nil
			}
			m.overlay = newPollForm(m)
			return nil
		}},
		{title: "Search in chat", hint: "/", action: func(m *Model) tea.Cmd {
			if m.peer.IsZero() {
				return nil
			}
			m.overlay = newSearch(m, false)
			return nil
		}},
		{title: "Search all chats", hint: keyCtrlF, action: func(m *Model) tea.Cmd {
			m.overlay = newSearch(m, true)
			return nil
		}},
		{title: savedMessages, action: func(m *Model) tea.Cmd {
			return tea.Batch(m.openDialog(m.st.Self(), 0), m.setFocus(focusComposer))
		}},
		{title: "Go to chat", action: func(m *Model) tea.Cmd {
			m.overlay = newChatPicker(m, "Go to chat", func(m *Model, peer client.PeerID) tea.Cmd {
				return tea.Batch(m.openDialog(peer, 0), m.setFocus(focusComposer))
			})
			return nil
		}},
		{title: "Mark chat as read", action: func(m *Model) tea.Cmd {
			d, ok := m.st.Dialog(m.peer)
			if !ok {
				return nil
			}
			peer := m.peer
			return m.run(func(ctx context.Context) error {
				return m.b.ReadHistory(ctx, peer, d.TopMessage)
			}, "marked as read")
		}},
		{title: "Go to pinned message", hint: "P", action: func(m *Model) tea.Cmd {
			if m.peer.IsZero() {
				return nil
			}
			return m.jumpPinned()
		}},
		{title: "Archive or unarchive chat", hint: "A", action: func(m *Model) tea.Cmd {
			if m.peer.IsZero() {
				return nil
			}
			return m.toggleArchive(m.peer)
		}},
		{title: "Reload chats", action: func(m *Model) tea.Cmd {
			m.loading = true
			ctx := m.ctx
			return func() tea.Msg { return dialogsLoadedMsg{err: m.b.LoadDialogs(ctx, dialogsPause)} }
		}},
		{title: "Keys", hint: "?", action: func(m *Model) tea.Cmd {
			m.overlay = &helpOverlay{}
			return nil
		}},
		{title: "Quit", hint: "q", action: func(m *Model) tea.Cmd { return m.quit() }},
	}
	for i, f := range m.folders {
		title := f.Title
		items = append(items, listItem{title: "Folder: " + title, action: func(m *Model) tea.Cmd {
			m.setFolder(i)
			return nil
		}})
	}
	return newListOverlay("Commands", items)
}

func newChatPicker(m *Model, title string, pick func(m *Model, peer client.PeerID) tea.Cmd) *listOverlay {
	var items []listItem
	for _, d := range m.st.Dialogs(nil, m.now()) {
		if d.Peer == nil {
			continue
		}
		name := d.Peer.Name
		if d.Peer.Self {
			name = savedMessages
		}
		hint := ""
		if d.Peer.Username != "" {
			hint = "@" + d.Peer.Username
		}
		peer := d.Dialog.Peer
		items = append(items, listItem{title: name, hint: hint, action: func(m *Model) tea.Cmd {
			return pick(m, peer)
		}})
	}
	return newListOverlay(title, items)
}

func newForwardPicker(m *Model, msg client.Message) *listOverlay {
	from := m.peer
	return newChatPicker(m, "Forward to", func(m *Model, to client.PeerID) tea.Cmd {
		name := m.st.Name(to)
		return m.run(func(ctx context.Context) error {
			return m.b.Forward(ctx, from, []int{msg.ID}, to)
		}, "forwarded to "+name)
	})
}

// searchOverlay searches messages of the open chat or of all chats.
type searchOverlay struct {
	global  bool
	input   textinput.Model
	query   string
	results []client.SearchResult
	cursor  int
	busy    bool
	err     string
}

func newSearch(m *Model, global bool) *searchOverlay {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = "search"
	in.Focus()
	if m.peer.IsZero() {
		global = true
	}
	return &searchOverlay{global: global, input: in}
}

func (s *searchOverlay) setResults(msg searchMsg) {
	s.busy = false
	s.err = ""
	if msg.err != nil {
		s.err = msg.err.Error()
		return
	}
	s.results = msg.results
	s.cursor = 0
}

func (s *searchOverlay) update(m *Model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case keyEsc, keyCtrlC:
			m.overlay = nil
			return nil
		case keyUp, keyCtrlP:
			s.cursor = max(s.cursor-1, 0)
			return nil
		case keyDown, keyCtrlN, keyTab:
			s.cursor = min(s.cursor+1, max(len(s.results)-1, 0))
			return nil
		case keyEnter:
			q := strings.TrimSpace(s.input.Value())
			if q != s.query && q != "" {
				return s.search(m, q)
			}
			if s.cursor < len(s.results) {
				r := s.results[s.cursor]
				m.overlay = nil
				return tea.Batch(m.openDialog(r.Dialog, r.Message.ID), m.setFocus(focusHistory))
			}
			return nil
		}
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	return cmd
}

func (s *searchOverlay) search(m *Model, q string) tea.Cmd {
	s.query = q
	s.busy = true
	global, peer, ctx := s.global, m.peer, m.ctx
	return func() tea.Msg {
		var (
			res []client.SearchResult
			err error
		)
		if global {
			res, err = m.b.SearchGlobal(ctx, q)
		} else {
			res, err = m.b.Search(ctx, peer, q)
		}
		return searchMsg{results: res, err: err, global: global}
	}
}

func (s *searchOverlay) view(m *Model) string {
	w := overlayWidth(m) - 4
	s.input.SetWidth(w - 2)
	rows := overlayRows(m) - 3
	title := "Search all chats"
	if !s.global {
		title = "Search in " + m.st.Name(m.peer)
	}
	var b strings.Builder
	b.WriteString(m.th.Bold.Render(title))
	b.WriteString("\n")
	b.WriteString(s.input.View())
	switch {
	case s.busy:
		b.WriteString("\n" + m.th.Faint.Render("searching…"))
	case s.err != "":
		b.WriteString("\n" + m.th.Error.Render(s.err))
	case s.query != "" && len(s.results) == 0:
		b.WriteString("\n" + m.th.Faint.Render("nothing found"))
	case s.query == "":
		b.WriteString("\n" + m.th.Faint.Render("enter to search"))
	}
	top := max(s.cursor-rows+1, 0)
	for i := top; i < len(s.results) && i < top+rows; i++ {
		r := s.results[i]
		date := shortTime(r.Message.Date, m.now())
		name, from := m.author(&r.Message)
		line := m.th.Name(from).Render(name) + ": " + preview(&r.Message)
		if s.global {
			line = m.th.Bold.Render(m.st.Name(r.Dialog)) + " · " + line
		}
		line = truncate(line, w-lipgloss.Width(date)-1)
		line = pad(line, w-lipgloss.Width(date)) + m.th.Faint.Render(date)
		if i == s.cursor {
			line = m.th.Selected.Render(line)
		}
		b.WriteString("\n")
		b.WriteString(line)
	}
	return m.th.Overlay.Width(w + 4).Render(b.String())
}
