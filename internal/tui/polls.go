package tui

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"github.com/gotd/cli/internal/client"
)

const pollBarWidth = 12

// pollLines renders a poll: the answers, with the results once we voted
// or the poll is closed, as Telegram shows them.
func (m *Model) pollLines(msg *client.Message, width int) []string {
	p := msg.Poll
	kind := "Anonymous poll"
	switch {
	case p.Quiz:
		kind = "Quiz"
	case p.Public:
		kind = "Poll"
	}
	if p.Closed {
		kind += ", closed"
	}
	lines := wrap(m.th.Bold.Render("📊 "+p.Question), width)
	lines = append(lines, m.th.Faint.Render(kind))
	results := p.Closed || p.Voted()
	for _, a := range p.Answers {
		mark := "○"
		switch {
		case p.Multiple && a.Chosen:
			mark = "☑"
		case p.Multiple:
			mark = "☐"
		case a.Chosen:
			mark = "●"
		}
		if !results {
			lines = append(lines, truncate(mark+" "+a.Text, width))
			continue
		}
		percent := 0
		if p.Total > 0 {
			percent = a.Voters * 100 / p.Total
		}
		filled := percent * pollBarWidth / 100
		bar := strings.Repeat("█", filled) + strings.Repeat("░", pollBarWidth-filled)
		line := fmt.Sprintf("%s %3d%% %s %s", mark, percent, bar, a.Text)
		switch {
		case p.Quiz && a.Correct:
			line = m.th.Gutter.Render(line + " ✓")
		case a.Chosen:
			line = m.th.Gutter.Render(line)
		}
		lines = append(lines, truncate(line, width))
	}
	votes := "No votes"
	switch {
	case p.Total == 1:
		votes = "1 vote"
	case p.Total > 1:
		votes = fmt.Sprintf("%d votes", p.Total)
	}
	if !p.Closed {
		votes += "  v"
	}
	lines = append(lines, m.th.Faint.Render(votes))
	if p.Solution != "" {
		lines = append(lines, wrap(m.th.Faint.Render("💡 "+p.Solution), width)...)
	}
	return lines
}

// voteOverlay answers the poll of a message: enter votes for the answer
// under the cursor, or with several answers allowed space marks them first.
type voteOverlay struct {
	msg    client.Message
	peer   client.PeerID
	marked map[int]bool
	cursor int
	// extra are the rows after the answers: retract, stop.
	extra []listItem
}

func newVoteOverlay(m *Model, msg client.Message) overlay {
	p := msg.Poll
	v := &voteOverlay{msg: msg, peer: m.peer, marked: map[int]bool{}}
	if p.Voted() && !p.Quiz && !p.Closed {
		v.extra = append(v.extra, listItem{title: "Retract vote", action: func(m *Model) tea.Cmd {
			return v.vote(m, nil)
		}})
	}
	if msg.Out && !p.Closed {
		v.extra = append(v.extra, listItem{title: "Stop poll", action: func(m *Model) tea.Cmd {
			peer, id, poll := v.peer, msg.ID, msg.Poll
			return m.run(func(ctx context.Context) error {
				return m.b.ClosePoll(ctx, peer, id, poll)
			}, "poll stopped")
		}})
	}
	return v
}

func (v *voteOverlay) vote(m *Model, answers []int) tea.Cmd {
	peer, id, poll := v.peer, v.msg.ID, v.msg.Poll
	status := "voted"
	if len(answers) == 0 {
		status = "vote retracted"
	}
	return m.run(func(ctx context.Context) error {
		return m.b.Vote(ctx, peer, id, poll, answers)
	}, status)
}

// canVote reports whether the poll takes our answers.
func (v *voteOverlay) canVote() bool {
	p := v.msg.Poll
	return !p.Closed && (!p.Quiz || !p.Voted())
}

func (v *voteOverlay) update(m *Model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	answers := len(v.msg.Poll.Answers)
	if !v.canVote() {
		answers = 0
	}
	rows := answers + len(v.extra)
	switch k.String() {
	case keyEsc, keyCtrlC, "q":
		m.overlay = nil
	case keyUp, "k", keyCtrlP:
		v.cursor = max(v.cursor-1, 0)
	case keyDown, "j", keyCtrlN, keyTab:
		v.cursor = min(v.cursor+1, max(rows-1, 0))
	case "space":
		if v.cursor < answers && v.msg.Poll.Multiple {
			v.marked[v.cursor] = !v.marked[v.cursor]
		}
	case keyEnter:
		m.overlay = nil
		if v.cursor >= answers {
			if i := v.cursor - answers; i < len(v.extra) {
				return v.extra[i].action(m)
			}
			return nil
		}
		var chosen []int
		for i := range answers {
			if v.marked[i] {
				chosen = append(chosen, i)
			}
		}
		if len(chosen) == 0 {
			chosen = []int{v.cursor}
		}
		return v.vote(m, chosen)
	}
	return nil
}

func (v *voteOverlay) view(m *Model) string {
	w := overlayWidth(m) - 4
	p := v.msg.Poll
	var b strings.Builder
	b.WriteString(m.th.Bold.Render(truncate(p.Question, w)))
	var rows []string
	if v.canVote() {
		for i, a := range p.Answers {
			mark := "○ "
			if p.Multiple {
				mark = "☐ "
				if v.marked[i] {
					mark = "☑ "
				}
			}
			rows = append(rows, mark+a.Text)
		}
	}
	for _, it := range v.extra {
		rows = append(rows, it.title)
	}
	for i, r := range rows {
		line := pad(truncate(r, w), w)
		if i == v.cursor {
			line = m.th.Selected.Render(line)
		}
		b.WriteString("\n" + line)
	}
	help := "enter vote  esc cancel"
	switch {
	case len(rows) == 0:
		help = "the poll takes no more answers"
	case p.Multiple && v.canVote():
		help = "space mark  enter vote  esc cancel"
	}
	b.WriteString("\n" + m.th.Faint.Render(help))
	return m.th.Overlay.Width(w + 4).Render(b.String())
}

// pollForm writes a new poll: the first line is the question, every other
// line an answer; a "* " before an answer makes the poll a quiz with that
// answer correct.
type pollForm struct {
	peer     client.PeerID
	reply    int
	input    textarea.Model
	multiple bool
	public   bool
	err      string
}

func newPollForm(m *Model) *pollForm {
	in := textarea.New()
	in.Placeholder = "Question\nAnswer\nAnswer"
	in.ShowLineNumbers = false
	in.SetHeight(8)
	in.Focus()
	reply := 0
	if m.topic > client.GeneralTopic {
		reply = m.topic
	}
	return &pollForm{peer: m.peer, reply: reply, input: in}
}

// poll parses the form.
func (f *pollForm) poll() (client.NewPoll, error) {
	var p client.NewPoll
	for _, l := range strings.Split(f.input.Value(), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if p.Question == "" {
			p.Question = l
			continue
		}
		if a, ok := strings.CutPrefix(l, "* "); ok {
			if p.Quiz {
				return p, fmt.Errorf("a quiz has one correct answer")
			}
			p.Quiz, p.Correct, l = true, len(p.Answers), strings.TrimSpace(a)
		}
		p.Answers = append(p.Answers, l)
	}
	if p.Question == "" || len(p.Answers) < 2 {
		return p, fmt.Errorf("write a question and at least two answers")
	}
	p.Multiple, p.Public = f.multiple && !p.Quiz, f.public
	return p, nil
}

func (f *pollForm) update(m *Model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case keyEsc:
			m.overlay = nil
			return nil
		case "ctrl+t":
			f.multiple = !f.multiple
			return nil
		case "ctrl+a":
			f.public = !f.public
			return nil
		case "ctrl+s":
			p, err := f.poll()
			if err != nil {
				f.err = err.Error()
				return nil
			}
			m.overlay = nil
			peer, reply := f.peer, f.reply
			return tea.Batch(m.run(func(ctx context.Context) error {
				return m.b.SendPoll(ctx, peer, p, reply)
			}, ""), m.toBottom())
		}
	}
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	return cmd
}

func (f *pollForm) view(m *Model) string {
	w := overlayWidth(m) - 4
	f.input.SetWidth(w)
	check := func(on bool, label, key string) string {
		box := "☐ "
		if on {
			box = "☑ "
		}
		return box + label + " " + m.th.Faint.Render(key)
	}
	var b strings.Builder
	b.WriteString(m.th.Bold.Render("New poll"))
	hint := "Question on the first line, then one answer per line; * marks the right answer of a quiz."
	b.WriteString("\n" + m.th.Faint.Render(truncate(hint, w)))
	b.WriteString("\n" + f.input.View())
	b.WriteString("\n" + check(f.multiple, "Multiple answers", "ctrl+t") + "   " + check(f.public, "Show voters", "ctrl+a"))
	if f.err != "" {
		b.WriteString("\n" + m.th.Error.Render(f.err))
	}
	b.WriteString("\n" + m.th.Faint.Render("ctrl+s send  esc cancel"))
	return m.th.Overlay.Width(w + 4).Render(b.String())
}
