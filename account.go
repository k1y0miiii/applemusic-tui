package main

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

func accountCmd(eng *engine.Engine) tea.Cmd {
	return func() tea.Msg {
		acct, err := eng.Account()
		return accountMsg{eng: eng, acct: acct, err: err}
	}
}

func signOutCmd(eng *engine.Engine) tea.Cmd {
	return func() tea.Msg {
		return signedOutMsg{eng: eng, err: eng.SignOut()}
	}
}

// Enter signs out. The browser shortcut opens the web profile directly
// from this panel. Other keys dismiss it without running player actions.
func (m model) updateAccount(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "enter" && m.eng != nil && !m.acctBusy {
		m.acctBusy = true
		return m, signOutCmd(m.eng)
	}
	m.acctOpen = false
	if !m.acctBusy && m.eng != nil && m.boundKey(msg.String()) == "B" {
		return m.updateKeys(msg)
	}
	return m, nil
}

// accountLines is the body of the overlay: who is signed in, then the action.
// Fetching the name is a round trip to Apple, so the overlay opens immediately
// and says so rather than waiting for it.
func (m model) accountLines() []string {
	who := "signed in"
	switch {
	case m.acctBusy:
		who = "signing out…"
	case m.acct.Name != "" && m.acct.Handle != "":
		who = m.acct.Name + " · @" + m.acct.Handle
	case m.acct.Name != "":
		who = m.acct.Name
	case m.acctLoading:
		who = "reading account…"
	}
	where := ""
	if m.acct.Storefront != "" {
		where = m.acct.Storefront
		if m.acct.Country != "" {
			where += " (" + m.acct.Country + ")"
		}
	} else if m.acct.Country != "" {
		where = m.acct.Country
	}
	filter := func(value *bool) string {
		if value == nil {
			return "unknown"
		}
		if *value {
			return "on"
		}
		return "off"
	}
	label := "MusicKit filter"
	if m.st.WebSettings {
		label = "Web settings"
	}
	status := "unknown"
	switch {
	case m.acctLoading:
		status = "checking…"
	case m.acct.ExplicitRestricted != nil && *m.acct.ExplicitRestricted:
		status = "restricted"
	case m.acct.ExplicitRestricted != nil:
		status = "no restriction listed"
	}
	return []string{who, where, label + " · profile " + filter(m.st.ProfileFilter) + " · queue " + filter(m.st.QueueFilter),
		"Explicit on web account · " + status}
}

func (m model) filterHint() string {
	if !m.acctLoading && m.acct.ExplicitRestricted != nil && *m.acct.ExplicitRestricted {
		prefix := ""
		if !m.st.BrowserVisible {
			prefix = m.shortcut("B") + " browser · "
		}
		return prefix + "Content Restrictions On → Explicit"
	}
	if m.st.ProfileFilter != nil && !*m.st.ProfileFilter && m.st.QueueFilter != nil && *m.st.QueueFilter {
		return "Select the album or playlist again to refresh the queue"
	}
	if m.st.BrowserVisible {
		return m.shortcut("B") + " hide browser · check Parental Controls"
	}
	return m.shortcut("B") + " show browser · check Parental Controls"
}

func (m model) accountView() string {
	pink := lipgloss.NewStyle().Foreground(accentHi)
	dim := lipgloss.NewStyle().Foreground(fgDim)
	faint := lipgloss.NewStyle().Foreground(fgFaint)

	lines := m.accountLines()
	action := " ↵  sign out"
	if m.acctBusy {
		action = " ↵  signing out…"
	}
	hint := " enter signs out · esc closes "

	// The box fits its own content; a fixed width would start truncating the
	// first time someone has a long profile name.
	iw := max(lipgloss.Width(hint), lipgloss.Width(action), 1+lipgloss.Width(m.filterHint()))
	for _, line := range lines {
		iw = max(iw, 1+lipgloss.Width(line))
	}
	iw = min(iw, max(20, m.w-6))

	body := []string{
		pad(" "+pink.Bold(true).Render(lines[0]), iw),
		pad(" "+dim.Render(lines[1]), iw),
		pad(" "+dim.Render(lines[2]), iw),
		pad(" "+dim.Render(lines[3]), iw),
		pad(" "+faint.Render(m.filterHint()), iw),
		pad(pink.Render(action), iw),
		pad("", iw),
		pad(faint.Render(hint), iw),
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(accent).
		Width(iw).Render(strings.Join(body, "\n"))
	title := pink.Bold(true).Render("ACCOUNT")
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, title+"\n"+box)
}
