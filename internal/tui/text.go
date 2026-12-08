package tui

import (
	"strings"
	"time"
	"unicode/utf16"

	"charm.land/lipgloss/v2"

	"github.com/gotd/td/tg"
)

type textFlags uint16

const (
	fBold textFlags = 1 << iota
	fItalic
	fUnderline
	fStrike
	fCode
	fLink
	fMention
	fSpoiler
	fQuote
)

type span struct {
	text  string
	flags textFlags
	url   string
}

// spans splits text by entities. Entity offsets count UTF-16 code units.
func spans(text string, entities []tg.MessageEntityClass) []span {
	runes := []rune(text)
	if len(entities) == 0 {
		return []span{{text: text}}
	}
	// UTF-16 offset of each rune.
	pos := make([]int, len(runes)+1)
	for i, r := range runes {
		pos[i+1] = pos[i] + utf16.RuneLen(r)
		if utf16.RuneLen(r) < 0 {
			pos[i+1] = pos[i] + 1
		}
	}
	flags := make([]textFlags, len(runes))
	urls := make([]string, len(runes))
	for _, e := range entities {
		var (
			f   textFlags
			url string
		)
		switch e := e.(type) {
		case *tg.MessageEntityBold:
			f = fBold
		case *tg.MessageEntityItalic:
			f = fItalic
		case *tg.MessageEntityUnderline:
			f = fUnderline
		case *tg.MessageEntityStrike:
			f = fStrike
		case *tg.MessageEntityCode, *tg.MessageEntityPre:
			f = fCode
		case *tg.MessageEntityURL:
			f = fLink
		case *tg.MessageEntityTextURL:
			f, url = fLink, e.URL
		case *tg.MessageEntityEmail, *tg.MessageEntityPhone:
			f = fLink
		case *tg.MessageEntityMention, *tg.MessageEntityMentionName, *tg.MessageEntityHashtag,
			*tg.MessageEntityCashtag, *tg.MessageEntityBotCommand:
			f = fMention
		case *tg.MessageEntitySpoiler:
			f = fSpoiler
		case *tg.MessageEntityBlockquote:
			f = fQuote
		default:
			continue
		}
		start, end := e.GetOffset(), e.GetOffset()+e.GetLength()
		for i := range runes {
			if pos[i] >= start && pos[i] < end {
				flags[i] |= f
				if url != "" {
					urls[i] = url
				}
			}
		}
	}
	var out []span
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && (flags[i] != flags[i-1] || urls[i] != urls[i-1] || r == '\n' || runes[i-1] == '\n') {
			out = append(out, span{text: b.String(), flags: flags[i-1], url: urls[i-1]})
			b.Reset()
		}
		b.WriteRune(r)
	}
	if b.Len() > 0 {
		out = append(out, span{text: b.String(), flags: flags[len(runes)-1], url: urls[len(runes)-1]})
	}
	return out
}

// renderText styles a message text. Spoilers are hidden unless reveal.
func renderText(th Theme, text string, entities []tg.MessageEntityClass, reveal bool) string {
	var b strings.Builder
	for _, s := range spans(text, entities) {
		if s.flags == 0 || s.text == "\n" {
			b.WriteString(s.text)
			continue
		}
		st := lipgloss.NewStyle()
		if s.flags&fBold != 0 {
			st = st.Bold(true)
		}
		if s.flags&(fItalic|fQuote) != 0 {
			st = st.Italic(true)
		}
		if s.flags&fUnderline != 0 {
			st = st.Underline(true)
		}
		if s.flags&fStrike != 0 {
			st = st.Strikethrough(true)
		}
		if s.flags&fCode != 0 {
			st = st.Foreground(th.Code.GetForeground())
		}
		if s.flags&fMention != 0 {
			st = st.Foreground(th.Mention.GetForeground())
		}
		if s.flags&fLink != 0 {
			st = st.Foreground(th.Link.GetForeground()).Underline(true)
			if s.url != "" {
				st = st.Hyperlink(s.url)
			}
		}
		t := s.text
		if s.flags&fSpoiler != 0 && !reveal {
			t = strings.Repeat("░", lipgloss.Width(t))
			st = lipgloss.NewStyle().Faint(true)
		}
		b.WriteString(st.Render(t))
	}
	return b.String()
}

// wrap wraps styled text to width.
func wrap(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	return strings.Split(lipgloss.Wrap(s, width, " -"), "\n")
}

// truncate cuts styled text to width with an ellipsis.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(width-1).Render(s) + "…"
}

// oneLine flattens text for previews.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// shortTime formats a time for the dialog list, as Telegram does: the time
// today, the weekday within a week, the date otherwise.
func shortTime(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t, now = t.Local(), now.Local()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour && t.Before(now):
		return t.Format("Mon")
	case y1 == y2:
		return t.Format("02 Jan")
	default:
		return t.Format("02.01.06")
	}
}

// dayTitle formats a date separator.
func dayTitle(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.Year() == now.Year() {
		return t.Format("2 January")
	}
	return t.Format("2 January 2006")
}

func sameDay(a, b time.Time) bool {
	a, b = a.Local(), b.Local()
	y1, m1, d1 := a.Date()
	y2, m2, d2 := b.Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}
