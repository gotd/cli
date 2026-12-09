package tui

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gotd/cli/internal/client"
)

type focus int

const (
	focusDialogs focus = iota
	focusHistory
	focusComposer
)

type composeMode int

const (
	composeNew composeMode = iota
	composeReply
	composeEdit
)

const (
	// narrowWidth: below it only one pane is shown.
	narrowWidth = 80
	// typingEvery is how often typing is sent while composing, as tdesktop
	// does (kSetMyActionForMs... 5 seconds).
	typingEvery = 5 * time.Second
	// dialogsPause spreads the pages of the dialog list.
	dialogsPause = 300 * time.Millisecond
	// preload: how many messages from an end of the loaded range start
	// loading the next page.
	preload = 10
	// quitWindow: ctrl+c twice within it quits.
	quitWindow = 2 * time.Second
)

// Options configure the program.
type Options struct {
	// Account is shown in the status bar.
	Account string
	Theme   *Theme
	// Now is the clock, for tests.
	Now func() time.Time
	// OpenURL opens links of bot buttons; nil copies them instead.
	OpenURL func(url string) error
}

// Model is the root Bubble Tea model.
type Model struct {
	ctx  context.Context
	b    Backend
	st   *client.State
	th   Theme
	opt  Options
	now  func() time.Time
	w, h int

	focus focus

	folders []client.Folder
	folder  int
	dialogs []client.DialogView
	cursor  int
	listTop int
	filter  string
	// filtering: typing goes to the dialog filter.
	filtering bool
	loading   bool

	peer client.PeerID
	// topic is the open thread: a forum topic, or the comments of a post
	// (threadTitle set); 0 for the whole dialog.
	topic       int
	threadTitle string
	hist        client.History
	// selID is the selected message; selBottom is the distance from the
	// bottom of the history pane to the bottom of the selected message.
	selID     int
	selBottom int
	// follow keeps the view at the newest message.
	follow       bool
	loadingOlder bool
	loadingNewer bool
	readSent     int
	// pinIdx is the pinned message shown in the bar, from the newest.
	pinIdx   int
	revealed map[int]bool

	composer   textarea.Model
	mode       composeMode
	modeMsg    client.Message
	lastTyping time.Time
	// cmdSel is the selected bot command suggestion.
	cmdSel int

	overlay overlay

	status    string
	statusErr bool
	quitAt    time.Time
}

// New creates the model.
func New(ctx context.Context, b Backend, opt Options) *Model {
	th := DefaultTheme()
	if opt.Theme != nil {
		th = *opt.Theme
	}
	now := opt.Now
	if now == nil {
		now = time.Now
	}
	ta := textarea.New()
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.Placeholder = "Message"
	ta.CharLimit = 4096
	ta.SetHeight(1)
	ta.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter", "shift+enter", "ctrl+j"))
	styles := ta.Styles()
	styles.Focused.CursorLine = lipgloss.NewStyle()
	ta.SetStyles(styles)

	m := &Model{
		ctx:      ctx,
		b:        b,
		st:       b.State(),
		th:       th,
		opt:      opt,
		now:      now,
		composer: ta,
		follow:   true,
		revealed: map[int]bool{},
		loading:  true,
	}
	m.folders = m.st.Folders()
	return m
}

// Messages.
type (
	changesMsg struct{}
	tickMsg    time.Time
	errMsg     struct{ err error }
	doneMsg    struct{ status string }
	loadedMsg  struct {
		peer  client.PeerID
		topic int
		mode  client.HistoryMode
		// jump selects this message after loading.
		jump int
		err  error
	}
	dialogsLoadedMsg struct{ err error }
	topicsMsg        struct {
		peer client.PeerID
		err  error
	}
	commentsMsg struct {
		group client.PeerID
		root  int
		err   error
	}
	searchMsg struct {
		results []client.SearchResult
		err     error
		global  bool
	}
)

func (m *Model) waitChanges() tea.Cmd {
	ch := m.b.Notify()
	return func() tea.Msg {
		select {
		case <-ch:
			return changesMsg{}
		case <-m.ctx.Done():
			return nil
		}
	}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// run runs f in the background and reports its error.
func (m *Model) run(f func(ctx context.Context) error, ok string) tea.Cmd {
	ctx := m.ctx
	return func() tea.Msg {
		if err := f(ctx); err != nil {
			return errMsg{err}
		}
		return doneMsg{status: ok}
	}
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	ctx := m.ctx
	return tea.Batch(
		m.waitChanges(),
		tick(),
		func() tea.Msg {
			return dialogsLoadedMsg{err: m.b.LoadDialogs(ctx, dialogsPause)}
		},
		m.run(m.b.LoadFolders, ""),
	)
}

func (m *Model) setStatus(s string, isErr bool) {
	m.status, m.statusErr = s, isErr
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.layoutComposer()
		return m, nil
	case changesMsg:
		m.applyChanges(m.b.TakeChanges())
		return m, tea.Batch(m.waitChanges(), m.afterHistory())
	case tickMsg:
		// Redraw typing and relative times.
		return m, tick()
	case errMsg:
		m.setStatus(msg.err.Error(), true)
		return m, nil
	case doneMsg:
		if msg.status != "" {
			m.setStatus(msg.status, false)
		}
		return m, nil
	case dialogsLoadedMsg:
		m.loading = false
		if msg.err != nil {
			m.setStatus("dialogs: "+msg.err.Error(), true)
		}
		return m, nil
	case loadedMsg:
		cmd := m.onLoaded(msg)
		return m, cmd
	case topicsMsg:
		m.onTopics(msg)
		return m, nil
	case commentsMsg:
		cmd := m.onComments(msg)
		return m, cmd
	case callbackMsg:
		cmd := m.onCallback(msg)
		return m, cmd
	case searchMsg:
		if s, ok := m.overlay.(*searchOverlay); ok {
			s.setResults(msg)
		}
		return m, nil
	case tea.KeyPressMsg:
		cmd := m.onKey(msg)
		return m, cmd
	case tea.PasteMsg:
		if m.overlay != nil {
			return m, m.overlay.update(m, msg)
		}
		if m.focus == focusComposer {
			var cmd tea.Cmd
			m.composer, cmd = m.composer.Update(msg)
			m.layoutComposer()
			return m, cmd
		}
		return m, nil
	case tea.MouseWheelMsg:
		cmd := m.onWheel(msg)
		return m, cmd
	}
	if m.focus == focusComposer {
		var cmd tea.Cmd
		m.composer, cmd = m.composer.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) currentFolder() *client.Folder {
	if m.folder < 0 || m.folder >= len(m.folders) {
		return nil
	}
	f := m.folders[m.folder]
	return &f
}

// refreshDialogs reloads the dialog list, keeping the cursor on the same
// dialog.
func (m *Model) refreshDialogs() {
	var cur client.PeerID
	if m.cursor >= 0 && m.cursor < len(m.dialogs) {
		cur = m.dialogs[m.cursor].Dialog.Peer
	}
	all := m.st.Dialogs(m.currentFolder(), m.now())
	if m.filter != "" {
		q := strings.ToLower(m.filter)
		filtered := all[:0]
		for _, d := range all {
			if d.Peer != nil && (strings.Contains(strings.ToLower(d.Peer.Name), q) ||
				strings.Contains(strings.ToLower(d.Peer.Username), q)) {
				filtered = append(filtered, d)
			}
		}
		all = filtered
	}
	m.dialogs = all
	m.cursor = 0
	for i, d := range m.dialogs {
		if d.Dialog.Peer == cur {
			m.cursor = i
			break
		}
	}
}

func (m *Model) applyChanges(c client.Changes) {
	if c.Folders {
		m.folders = m.st.Folders()
		if m.folder >= len(m.folders) {
			m.folder = 0
		}
	}
	if c.Dialogs || c.Folders {
		m.refreshDialogs()
	}
	if !m.peer.IsZero() && c.HasHistory(m.peer) {
		m.refreshHistory()
	}
}

// Run starts the program.
func Run(ctx context.Context, b Backend, opt Options) error {
	m := New(ctx, b, opt)
	p := tea.NewProgram(m, tea.WithContext(ctx))
	_, err := p.Run()
	if m.peer.IsZero() {
		return err
	}
	// Keep what was typed.
	if text := strings.TrimSpace(m.composer.Value()); m.mode != composeEdit {
		if d, ok := m.st.Dialog(m.peer); ok && d.Draft.Text != text {
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_ = b.SaveDraft(saveCtx, m.peer, text, m.replyTo())
		}
	}
	return err
}
