package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gotd/cli/internal/client"
)

// groupWindow: messages of one author within it share a header, as in
// Telegram Desktop (history/view/history_view_message.cpp, attach to
// previous: 15 minutes).
const groupWindow = 15 * time.Minute

// openDialog opens a dialog: saves the draft of the previous one, loads the
// history and puts the draft of the new one in the composer. A non-zero
// anchor jumps to that message.
func (m *Model) openDialog(peer client.PeerID, anchor int) tea.Cmd {
	var cmds []tea.Cmd
	if !m.peer.IsZero() && m.peer != peer {
		cmds = append(cmds, m.saveDraft())
	}
	if m.peer == peer {
		if anchor != 0 {
			cmds = append(cmds, m.jump(anchor))
		}
		return tea.Batch(cmds...)
	}
	m.peer = peer
	m.topic = 0
	m.threadTitle = ""
	m.follow = true
	m.selID = 0
	m.selBottom = 0
	m.readSent = 0
	m.pinIdx = 0
	m.cmdSel = 0
	m.revealed = map[int]bool{}
	m.loadingOlder, m.loadingNewer = false, false
	m.mode = composeNew
	m.composer.Reset()
	if d, ok := m.st.Dialog(peer); ok && d.Draft.Text != "" {
		m.composer.SetValue(d.Draft.Text)
		if d.Draft.ReplyTo != 0 {
			m.mode = composeReply
			m.modeMsg = client.Message{ID: d.Draft.ReplyTo}
		}
	}
	m.layoutComposer()
	m.refreshHistory()
	cmds = append(cmds, m.loadPinned(peer), m.loadBotInfo(peer))
	if anchor != 0 {
		return tea.Batch(append(cmds, m.jump(anchor))...)
	}
	if p, ok := m.st.Peer(peer); ok && p.Forum {
		// A forum opens on its topics.
		cmds = append(cmds, m.loadTopics(peer))
	}
	h := m.st.Thread(peer, m.topic)
	if len(h.Messages) == 0 || !h.AtEnd {
		m.loadingNewer = true
		cmds = append(cmds, m.load(peer, client.Around, 0, 0))
	}
	cmds = append(cmds, m.afterHistory())
	return tea.Batch(cmds...)
}

// jump selects a message of the open dialog, loading history around it if
// it isn't loaded.
func (m *Model) jump(id int) tea.Cmd {
	if m.index(id) >= 0 {
		m.selectMessage(id)
		return m.afterHistory()
	}
	m.follow = false
	m.loadingNewer, m.loadingOlder = true, true
	return m.load(m.peer, client.Around, id, id)
}

// openTopic opens a topic of the open forum, or the whole dialog for 0.
func (m *Model) openTopic(topic int) tea.Cmd {
	if m.topic == topic {
		return nil
	}
	m.topic = topic
	m.follow = true
	m.selID = 0
	m.selBottom = 0
	m.readSent = 0
	m.revealed = map[int]bool{}
	m.loadingOlder, m.loadingNewer = false, false
	m.refreshHistory()
	var cmds []tea.Cmd
	h := m.st.Thread(m.peer, topic)
	if len(h.Messages) == 0 || !h.AtEnd {
		m.loadingNewer = true
		cmds = append(cmds, m.load(m.peer, client.Around, 0, 0))
	}
	return tea.Batch(append(cmds, m.afterHistory(), m.setFocus(focusComposer))...)
}

// loadTopics loads the topics of a forum to pick one.
func (m *Model) loadTopics(peer client.PeerID) tea.Cmd {
	ctx := m.ctx
	return func() tea.Msg {
		return topicsMsg{peer: peer, err: m.b.LoadTopics(ctx, peer)}
	}
}

func (m *Model) onTopics(msg topicsMsg) {
	if msg.err != nil {
		m.setStatus("topics: "+msg.err.Error(), true)
		return
	}
	if msg.peer == m.peer && m.overlay == nil {
		m.overlay = newTopicPicker(m)
	}
}

// openComments opens the comments of the selected post.
func (m *Model) openComments() tea.Cmd {
	msg, ok := m.selected()
	if !ok || msg.Comments == nil {
		m.setStatus("no comments", false)
		return nil
	}
	ctx, peer := m.ctx, m.peer
	return func() tea.Msg {
		group, root, err := m.b.OpenComments(ctx, peer, msg.ID)
		return commentsMsg{group: group, root: root, err: err}
	}
}

func (m *Model) onComments(msg commentsMsg) tea.Cmd {
	if msg.err != nil {
		m.setStatus("comments: "+msg.err.Error(), true)
		return nil
	}
	open := m.openDialog(msg.group, 0)
	m.threadTitle = "Comments"
	return tea.Batch(open, m.openTopic(msg.root))
}

// topicTitle is the title of the open thread, empty when none is open.
func (m *Model) topicTitle() string {
	if m.topic == 0 {
		return ""
	}
	if m.threadTitle != "" {
		return m.threadTitle
	}
	if t, ok := m.st.Topic(m.peer, m.topic); ok {
		return t.Title
	}
	return "Topic"
}

func (m *Model) saveDraft() tea.Cmd {
	if m.peer.IsZero() || m.mode == composeEdit {
		return nil
	}
	text := strings.TrimSpace(m.composer.Value())
	d, ok := m.st.Dialog(m.peer)
	if !ok || d.Draft.Text == text {
		return nil
	}
	peer, reply := m.peer, m.replyTo()
	return m.run(func(ctx context.Context) error {
		return m.b.SaveDraft(ctx, peer, text, reply)
	}, "")
}

func (m *Model) replyTo() int {
	if m.mode == composeReply {
		return m.modeMsg.ID
	}
	return 0
}

func (m *Model) load(peer client.PeerID, mode client.HistoryMode, anchor, jump int) tea.Cmd {
	ctx, topic := m.ctx, m.topic
	return func() tea.Msg {
		var err error
		if topic == 0 {
			err = m.b.LoadHistory(ctx, peer, mode, anchor)
		} else {
			err = m.b.LoadThread(ctx, peer, topic, mode, anchor)
		}
		return loadedMsg{peer: peer, topic: topic, mode: mode, jump: jump, err: err}
	}
}

func (m *Model) onLoaded(msg loadedMsg) tea.Cmd {
	switch msg.mode {
	case client.Older:
		m.loadingOlder = false
	case client.Newer:
		m.loadingNewer = false
	case client.Around:
		m.loadingNewer = false
		m.loadingOlder = false
	}
	if msg.err != nil {
		m.setStatus("history: "+msg.err.Error(), true)
		return nil
	}
	if msg.peer != m.peer || msg.topic != m.topic {
		return nil
	}
	m.refreshHistory()
	if msg.jump != 0 {
		m.selectMessage(msg.jump)
	}
	return m.afterHistory()
}

// selectMessage selects a message and centers it.
func (m *Model) selectMessage(id int) {
	i := m.index(id)
	if i < 0 {
		// The nearest older message.
		for j := len(m.hist.Messages) - 1; j >= 0; j-- {
			if m.hist.Messages[j].ID <= id {
				i = j
				break
			}
		}
		if i < 0 {
			return
		}
	}
	m.selID = m.hist.Messages[i].ID
	m.follow = false
	m.selBottom = m.historyHeight() / 2
	m.focus = focusHistory
	m.composer.Blur()
}

func (m *Model) refreshHistory() {
	m.hist = m.st.Thread(m.peer, m.topic)
	if len(m.hist.Messages) == 0 {
		m.selID = 0
		return
	}
	if m.follow && m.hist.AtEnd {
		m.selID = m.hist.Messages[len(m.hist.Messages)-1].ID
		m.selBottom = 0
		return
	}
	if m.index(m.selID) < 0 {
		// The selected message is gone: select its neighbor.
		i, _ := slices.BinarySearchFunc(m.hist.Messages, m.selID, func(msg client.Message, id int) int { return msg.ID - id })
		if i >= len(m.hist.Messages) {
			i = len(m.hist.Messages) - 1
		}
		m.selID = m.hist.Messages[i].ID
	}
}

func (m *Model) index(id int) int {
	i, ok := slices.BinarySearchFunc(m.hist.Messages, id, func(msg client.Message, id int) int { return msg.ID - id })
	if !ok {
		return -1
	}
	return i
}

func (m *Model) selected() (client.Message, bool) {
	i := m.index(m.selID)
	if i < 0 {
		return client.Message{}, false
	}
	return m.hist.Messages[i], true
}

// afterHistory loads more history near the ends of the view and marks
// messages read when the newest one is on screen.
func (m *Model) afterHistory() tea.Cmd {
	if m.peer.IsZero() {
		return nil
	}
	var cmds []tea.Cmd
	i := m.index(m.selID)
	n := len(m.hist.Messages)
	if n > 0 && i >= 0 {
		first, last := m.visibleRange()
		if first < preload && !m.hist.AtStart && !m.loadingOlder {
			m.loadingOlder = true
			cmds = append(cmds, m.load(m.peer, client.Older, 0, 0))
		}
		if last >= n-preload && !m.hist.AtEnd && !m.loadingNewer {
			m.loadingNewer = true
			cmds = append(cmds, m.load(m.peer, client.Newer, 0, 0))
		}
		// The newest message is visible: read up to it.
		if m.hist.AtEnd && last == n-1 && m.topic != 0 {
			cmds = append(cmds, m.readTopic(m.hist.Messages[n-1].ID))
		}
		if m.hist.AtEnd && last == n-1 && m.topic == 0 {
			if d, ok := m.st.Dialog(m.peer); ok && (d.Unread() || d.ReadInboxMaxID < m.hist.Messages[n-1].ID) {
				maxID := m.hist.Messages[n-1].ID
				if maxID > m.readSent && (d.UnreadCount > 0 || d.UnreadMark) {
					m.readSent = maxID
					peer := m.peer
					cmds = append(cmds, m.run(func(ctx context.Context) error {
						return m.b.ReadHistory(ctx, peer, maxID)
					}, ""))
				}
			}
		}
	}
	return tea.Batch(cmds...)
}

// readTopic reads the open topic up to maxID when it has unread messages.
func (m *Model) readTopic(maxID int) tea.Cmd {
	t, ok := m.st.Topic(m.peer, m.topic)
	if maxID <= m.readSent || (ok && t.UnreadCount == 0 && t.ReadInboxMaxID >= maxID) {
		return nil
	}
	m.readSent = maxID
	peer, topic := m.peer, m.topic
	return m.run(func(ctx context.Context) error {
		return m.b.ReadTopic(ctx, peer, topic, maxID)
	}, "")
}

func (m *Model) moveSelection(delta int) tea.Cmd {
	n := len(m.hist.Messages)
	if n == 0 {
		return nil
	}
	i := m.index(m.selID)
	if i < 0 {
		i = n - 1
	}
	j := min(max(i+delta, 0), n-1)
	if j == i {
		if delta > 0 && m.hist.AtEnd {
			m.follow = true
			m.selBottom = 0
		}
		return m.afterHistory()
	}
	// Keep the selection on screen with the least scrolling.
	hh := m.historyHeight()
	w := m.historyWidth()
	if delta > 0 {
		for k := i + 1; k <= j; k++ {
			m.selBottom -= len(m.renderBlock(k, w))
		}
	} else {
		for k := i; k > j; k-- {
			m.selBottom += len(m.renderBlock(k, w))
		}
	}
	m.selID = m.hist.Messages[j].ID
	selH := len(m.renderBlock(j, w))
	if m.selBottom < 0 {
		m.selBottom = 0
	}
	if m.selBottom+selH > hh {
		m.selBottom = max(hh-selH, 0)
	}
	m.follow = j == n-1 && m.hist.AtEnd && m.selBottom == 0
	return m.afterHistory()
}

func (m *Model) toBottom() tea.Cmd {
	if !m.hist.AtEnd {
		m.follow = true
		m.loadingNewer = true
		return m.load(m.peer, client.Around, 0, 0)
	}
	m.follow = true
	if n := len(m.hist.Messages); n > 0 {
		m.selID = m.hist.Messages[n-1].ID
	}
	m.selBottom = 0
	return m.afterHistory()
}

// renderBlock renders the message at index i, with its date separator and
// header, prefixed with the selection gutter.
func (m *Model) renderBlock(i, width int) []string {
	msg := m.hist.Messages[i]
	var prev *client.Message
	if i > 0 {
		prev = &m.hist.Messages[i-1]
	}
	selected := msg.ID == m.selID && m.focus == focusHistory
	inner := max(width-2, 10)
	var lines []string
	now := m.now()
	if prev == nil || !sameDay(prev.Date, msg.Date) {
		title := " " + dayTitle(msg.Date, now) + " "
		pad := max((width-lipgloss.Width(title))/2, 0)
		lines = append(lines, m.th.Date.Render(strings.Repeat("─", pad)+title+strings.Repeat("─", max(width-pad-lipgloss.Width(title), 0))))
	}
	var body []string
	if msg.IsService() {
		body = append(body, wrap(m.th.Service.Render(msg.Service), inner)...)
	} else {
		if m.needsHeader(prev, &msg) {
			body = append(body, m.header(&msg, inner))
		}
		if msg.FwdFrom != "" {
			body = append(body, m.th.Faint.Render("Forwarded from ")+m.th.Bold.Render(msg.FwdFrom))
		}
		// In a thread, a reply to its first message is no reply.
		if msg.ReplyTo != 0 && msg.ReplyTo != m.topic {
			body = append(body, truncate(m.th.Gutter.Render("┃ ")+m.replyPreview(msg.ReplyTo), inner))
		}
		switch {
		case msg.Poll != nil:
			body = append(body, m.pollLines(&msg, inner)...)
		case msg.Media != "":
			body = append(body, m.th.Media.Render("["+msg.Media+"]"))
		}
		if msg.Text != "" {
			body = append(body, wrap(renderText(m.th, msg.Text, msg.Entities, m.revealed[msg.ID]), inner)...)
		}
		body = append(body, m.buttonsLines(&msg, inner)...)
		if len(msg.Reactions) > 0 {
			body = append(body, wrap(m.reactionsLine(&msg), inner)...)
		}
		if c := msg.Comments; c != nil {
			body = append(body, m.commentsLine(c))
		}
		if len(body) == 0 {
			body = append(body, m.th.Faint.Render("(empty)"))
		}
	}
	gutter := "  "
	if selected {
		gutter = m.th.Gutter.Render("▌ ")
	}
	for _, l := range body {
		lines = append(lines, gutter+l)
	}
	return lines
}

func (m *Model) needsHeader(prev, msg *client.Message) bool {
	if prev == nil || prev.IsService() || !sameDay(prev.Date, msg.Date) {
		return true
	}
	if prev.From != msg.From || prev.Out != msg.Out || prev.PostAuthor != msg.PostAuthor {
		return true
	}
	return msg.Date.Sub(prev.Date) > groupWindow
}

func (m *Model) author(msg *client.Message) (string, client.PeerID) {
	from := msg.From
	if from.IsZero() {
		from = msg.Peer
	}
	if msg.Out {
		return "You", m.st.Self()
	}
	name := m.st.Name(from)
	if msg.PostAuthor != "" {
		name += " (" + msg.PostAuthor + ")"
	}
	return name, from
}

func (m *Model) header(msg *client.Message, width int) string {
	name, from := m.author(msg)
	left := m.th.Name(from).Render(name) + "  " + m.th.Faint.Render(msg.Date.Local().Format("15:04"))
	if !msg.EditDate.IsZero() {
		left += m.th.Faint.Render(" edited")
	}
	if msg.Pinned {
		left += m.th.Faint.Render(" pinned")
	}
	right := ""
	if msg.Out {
		right = m.ticks(msg)
	}
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return truncate(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) ticks(msg *client.Message) string {
	d, ok := m.st.Dialog(m.peer)
	if ok && msg.ID <= d.ReadOutboxMaxID {
		return m.th.Gutter.Render("✓✓")
	}
	if t, ok := m.st.Topic(m.peer, msg.TopicKey()); ok && msg.ID <= t.ReadOutboxMaxID {
		return m.th.Gutter.Render("✓✓")
	}
	return m.th.Faint.Render("✓")
}

func (m *Model) replyPreview(id int) string {
	r, ok := m.st.Message(m.peer, id)
	if !ok {
		return m.th.Faint.Render("reply to a message")
	}
	name, from := m.author(&r)
	return m.th.Name(from).Render(name) + " " + m.th.Faint.Render(preview(&r))
}

// preview is a one-line summary of a message.
func preview(msg *client.Message) string {
	switch {
	case msg.IsService():
		return msg.Service
	case msg.Media != "" && msg.Text != "":
		return msg.Media + ", " + oneLine(msg.Text)
	case msg.Media != "":
		return msg.Media
	default:
		return oneLine(msg.Text)
	}
}

// visibleRange returns the indexes of the first and last messages on
// screen.
func (m *Model) visibleRange() (first, last int) {
	_, first, last = m.layoutHistory(m.historyWidth(), m.historyHeight())
	return first, last
}

// layoutHistory places messages around the selected one. It returns the
// lines of the pane and the indexes of the first and last visible messages.
func (m *Model) layoutHistory(width, height int) (lines []string, first, last int) {
	n := len(m.hist.Messages)
	sel := m.index(m.selID)
	if n == 0 || sel < 0 || height <= 0 {
		return nil, 0, -1
	}
	selLines := m.renderBlock(sel, width)
	// Below the selection.
	var below []string
	last = sel
	for j := sel + 1; j < n && len(below) < m.selBottom; j++ {
		below = append(below, m.renderBlock(j, width)...)
		last = j
	}
	if len(below) < m.selBottom {
		// Not enough below: the selection moves down.
		m.selBottom = len(below)
	}
	// Above, until the pane is full.
	room := height - len(selLines) - m.selBottom
	var above []string
	first = sel
	for j := sel - 1; j >= 0 && len(above) < room; j-- {
		above = append(m.renderBlock(j, width), above...)
		first = j
	}
	all := append(append(above, selLines...), below...)
	// The selection's bottom sits selBottom lines above the pane bottom.
	end := len(above) + len(selLines) + m.selBottom
	end = min(end, len(all))
	start := max(end-height, 0)
	lines = all[start:end]
	// The top message may be cut; it still counts as visible.
	return lines, first, last
}

// historyView renders the history pane with its header.
func (m *Model) historyView(width, height int) string {
	if m.peer.IsZero() {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center,
			m.th.Faint.Render("Select a chat to start messaging"))
	}
	head := m.chatHeader(width)
	composer := m.composerView(width)
	bodyH := height - lipgloss.Height(head) - lipgloss.Height(composer)
	typing := m.st.TypingNames(m.peer, m.now())
	histH := bodyH
	if len(typing) > 0 && bodyH > 1 {
		histH--
	}
	lines, _, _ := m.layoutHistory(width, histH)
	if len(lines) == 0 {
		switch {
		case m.loadingNewer || m.loadingOlder:
			lines = []string{m.th.Faint.Render("  Loading…")}
		default:
			lines = []string{m.th.Faint.Render("  No messages here yet")}
		}
	}
	for len(lines) < histH {
		lines = append([]string{""}, lines...)
	}
	if histH < bodyH {
		lines = append(lines, m.th.Typing.Render(truncate("  "+strings.Join(typing, ", ")+"…", width)))
	}
	body := lipgloss.NewStyle().Width(width).Height(bodyH).MaxHeight(bodyH).Render(strings.Join(lines, "\n"))
	return lipgloss.JoinVertical(lipgloss.Left, head, body, composer)
}

func (m *Model) chatHeader(width int) string {
	p, _ := m.st.Peer(m.peer)
	name := p.Name
	if p.Self {
		name = savedMessages
	}
	title := m.th.Bold.Render(name)
	if t := m.topicTitle(); t != "" {
		title += m.th.Faint.Render(" › ") + m.th.Bold.Render(t)
	}
	sub := m.peerStatus(&p)
	line := truncate(title+"  "+m.th.Faint.Render(sub), width)
	if bar, ok := m.pinnedBar(width); ok {
		line += "\n" + bar
	}
	return line + "\n" + m.th.Border.Render(strings.Repeat("─", width))
}

func (m *Model) peerStatus(p *client.Peer) string {
	now := m.now()
	switch {
	case p.Self:
		return ""
	case p.ID.Kind == client.KindUser && p.Bot:
		return "bot"
	case p.ID.Kind == client.KindUser:
		s := p.Status
		switch {
		case s.Online && s.Expires.After(now):
			return "online"
		case !s.LastSeen.IsZero():
			return "last seen " + lastSeen(s.LastSeen, now)
		case s.Online:
			return "last seen " + lastSeen(s.Expires, now)
		case s.Approx != "":
			return "last seen " + s.Approx
		}
		return ""
	case p.Broadcast:
		return "channel"
	default:
		return "group"
	}
}

func lastSeen(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case sameDay(t, now):
		return "at " + t.Local().Format("15:04")
	case sameDay(t, now.AddDate(0, 0, -1)):
		return "yesterday at " + t.Local().Format("15:04")
	default:
		return t.Local().Format("02.01.06")
	}
}

// commentsLine is the comment count of a post, with its unread mark.
func (m *Model) commentsLine(c *client.Comments) string {
	text := "Leave a comment"
	switch {
	case c.Count == 1:
		text = "1 comment"
	case c.Count > 1:
		text = strconv.Itoa(c.Count) + " comments"
	}
	line := m.th.Faint.Render("💬 " + text)
	if c.Unread() {
		line += m.th.Gutter.Render(" •")
	}
	return line + m.th.Faint.Render("  c")
}
