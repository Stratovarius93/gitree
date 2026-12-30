package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Stratovarius93/gitree/internal/colors"
	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// committedColor highlights files that have been committed in the WIP flow and
// are ready to be pushed with p.
const committedColor = colors.Blue

// committedFile is a file committed during the current // WIP session, kept in
// the bottom-left quadrant in a distinct color until pushed.
type committedFile struct {
	File       git.FileChange
	CommitHash string
	Subject    string
}

// wipPushState is the centered modal shown while pushing (and after push
// finishes, displaying the log and [ OK ] button).
type wipPushState struct {
	running bool
	dest    string
	log     []string
	err     string
}

// wipConfirmState is a centered confirmation or notice modal stacked over // WIP
// (used by d / D file discard actions).
type wipConfirmState struct {
	title   string
	text    string
	yesOnly bool
	info    bool
	run     func(Model) (Model, tea.Cmd)
}

type (
	wipStageDoneMsg struct {
		focusPane previewPane // -1 keeps current focus
		err       error
	}
	wipCommitDoneMsg struct {
		hash    string
		subject string
		staged  []git.FileChange
		output  string
		err     error
	}
	wipPushDoneMsg struct {
		dest string
		log  string
		err  error
	}
)

func newWIPCommitInput() textinput.Model {
	ti := textinput.New()
	ti.Prompt = "> "
	ti.Placeholder = "Press c to write commit message…"
	ti.Cursor.SetMode(cursor.CursorStatic)
	ti.Width = 36
	return ti
}

func (p previewState) wipBottomLen() int {
	return len(p.staged) + len(p.committed)
}

func (m *Model) clampWIPSelection() {
	p := &m.preview
	uRows, sRows := m.wipBoxListRows()
	topLen := len(p.wipTopRows())
	p.uSel = max(min(p.uSel, topLen-1), 0)
	p.uOff = visibleOffset(p.uOff, p.uSel, uRows, topLen)
	botLen := len(p.wipBottomRows())
	p.sSel = max(min(p.sSel, botLen-1), 0)
	p.sOff = visibleOffset(p.sOff, p.sSel, sRows, botLen)
}

// wipLayout computes the vertical heights of the left-column sections in // WIP:
// summary header lines, top box (Changes), bottom box (Staged / Ready), and
// commit input box.
func (m Model) wipLayout(w, h int) (hdr []string, topH, botH, commitH int) {
	if h < 9 {
		return nil, h, 0, 0
	}
	if h >= 13 {
		hdr = m.previewHeaderLines(w)
		if len(hdr) > 2 {
			hdr = hdr[:2]
		}
	}
	commitH = 3
	if m.preview.commitErr != "" && h-len(hdr) >= 12 {
		commitH = 4
	}
	rem := h - len(hdr) - commitH
	topH = max((rem+1)/2, 3)
	botH = max(rem-topH, 3)
	if len(hdr)+topH+botH+commitH > h {
		hdr = nil
		rem = h - commitH
		topH = rem / 2
		botH = rem - topH
	}
	return hdr, topH, botH, commitH
}

func (m Model) wipBoxListRows() (uRows, sRows int) {
	lw, _, _ := m.previewColumns()
	bh := m.previewBodyHeight()
	_, topH, botH, _ := m.wipLayout(lw, bh)
	if botH == 0 {
		rows := max(topH-2, 1)
		return rows, rows
	}
	return max(topH-2, 1), max(botH-2, 1)
}

func (m Model) wipActiveListRows() int {
	uRows, sRows := m.wipBoxListRows()
	if m.preview.focus == paneStaged {
		return sRows
	}
	return uRows
}

// updateWIPPreview handles keys in // WIP when neither commit input nor push
// modal is active.
func (m Model) updateWIPPreview(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := &m.preview
	if isTreeToggleKey(msg) {
		return m.togglePreviewTreeMode()
	}
	switch {
	case key.Matches(msg, keys.Esc):
		if p.focus == paneDiff {
			p.focus = p.lastListPane
			return m, nil
		}
		m.mode = ModeList
		m.preview = previewState{}
		return m, nil
	case key.Matches(msg, keys.Tab):
		return m.cycleWIPPane(1)
	case key.Matches(msg, keys.ShiftTab):
		return m.cycleWIPPane(-1)
	case msg.String() == "c":
		return m.focusWIPCommit()
	case msg.String() == "p", msg.String() == "P":
		return m.startWIPPush()
	case msg.String() == "a":
		if p.focus != paneDiff {
			return m.toggleStageAll()
		}
	case msg.String() == "d":
		if p.focus != paneDiff {
			return m.askWIPDiscardSelected()
		}
	case msg.String() == "D":
		if p.focus != paneDiff {
			return m.askWIPDiscardAll()
		}
	}

	if p.focus == paneDiff {
		vp := &p.vp
		switch {
		case key.Matches(msg, keys.Down):
			vp.LineDown(1)
		case key.Matches(msg, keys.Up):
			vp.LineUp(1)
		case key.Matches(msg, keys.HalfDown):
			vp.HalfViewDown()
		case key.Matches(msg, keys.HalfUp):
			vp.HalfViewUp()
		case key.Matches(msg, keys.Top):
			vp.GotoTop()
		case key.Matches(msg, keys.Bottom):
			vp.GotoBottom()
		}
		return m, nil
	}

	if key.Matches(msg, keys.Space) {
		return m.toggleStageSelected()
	}

	uRows, sRows := m.wipBoxListRows()
	if p.focus == paneStaged {
		if handled, diffChanged := applyTreeNavKey(p, p.wipBottomRows, &p.sSel, &p.sOff, sRows, collapseStaged, msg.String()); handled {
			if diffChanged {
				return m, m.debouncePreviewDiff()
			}
			return m, nil
		}
	} else {
		if handled, diffChanged := applyTreeNavKey(p, p.wipTopRows, &p.uSel, &p.uOff, uRows, collapseUnstaged, msg.String()); handled {
			if diffChanged {
				return m, m.debouncePreviewDiff()
			}
			return m, nil
		}
	}

	if key.Matches(msg, keys.Enter) {
		if p.focus == paneStaged {
			if len(p.staged) > 0 {
				return m.focusWIPCommit()
			}
			if len(p.committed) > 0 {
				return m.startWIPPush()
			}
		}
		if _, _, ok := m.selectedPreviewTarget(); ok {
			p.focus = paneDiff
		}
		return m, nil
	}

	if p.focus == paneStaged {
		before := p.sSel
		n := len(p.wipBottomRows())
		switch {
		case key.Matches(msg, keys.Down):
			p.sSel++
		case key.Matches(msg, keys.Up):
			p.sSel--
		case key.Matches(msg, keys.Top):
			p.sSel = 0
		case key.Matches(msg, keys.Bottom):
			p.sSel = n - 1
		case key.Matches(msg, keys.HalfDown):
			p.sSel += max(sRows/2, 1)
		case key.Matches(msg, keys.HalfUp):
			p.sSel -= max(sRows/2, 1)
		}
		p.sSel = max(min(p.sSel, n-1), 0)
		p.sOff = visibleOffset(p.sOff, p.sSel, sRows, n)
		if p.sSel != before {
			return m, m.debouncePreviewDiff()
		}
		return m, nil
	}

	// paneChanges
	before := p.uSel
	n := len(p.wipTopRows())
	switch {
	case key.Matches(msg, keys.Down):
		p.uSel++
	case key.Matches(msg, keys.Up):
		p.uSel--
	case key.Matches(msg, keys.Top):
		p.uSel = 0
	case key.Matches(msg, keys.Bottom):
		p.uSel = n - 1
	case key.Matches(msg, keys.HalfDown):
		p.uSel += max(uRows/2, 1)
	case key.Matches(msg, keys.HalfUp):
		p.uSel -= max(uRows/2, 1)
	}
	p.uSel = max(min(p.uSel, n-1), 0)
	p.uOff = visibleOffset(p.uOff, p.uSel, uRows, n)
	if p.uSel != before {
		return m, m.debouncePreviewDiff()
	}
	return m, nil
}

func (m Model) cycleWIPPane(dir int) (tea.Model, tea.Cmd) {
	order := []previewPane{paneChanges, paneStaged, paneDiff}
	idx := slices.Index(order, m.preview.focus)
	if idx < 0 {
		idx = 0
	}
	next := order[(idx+dir+len(order))%len(order)]
	prevList := m.preview.lastListPane
	m.preview.focus = next
	if next == paneChanges || next == paneStaged {
		m.preview.lastListPane = next
		if next != prevList {
			return m, m.debouncePreviewDiff()
		}
	}
	return m, nil
}

func (m Model) focusWIPCommit() (tea.Model, tea.Cmd) {
	lw, _, _ := m.previewColumns()
	m.preview.commitErr = ""
	m.preview.commitInput.Width = max(lw-6, 10)
	m.preview.commitInput.Focus()
	m.preview.focus = paneCommit
	return m, nil
}

func (m Model) updateWIPCommitInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.Type == tea.KeyCtrlC:
		return m, tea.Quit
	case key.Matches(msg, keys.Esc), key.Matches(msg, keys.Tab), key.Matches(msg, keys.ShiftTab):
		m.preview.commitInput.Blur()
		m.preview.commitErr = ""
		if m.preview.wipBottomLen() > 0 {
			m.preview.focus = paneStaged
			m.preview.lastListPane = paneStaged
		} else {
			m.preview.focus = paneChanges
			m.preview.lastListPane = paneChanges
		}
		return m, m.loadPreviewDiffNow()
	case key.Matches(msg, keys.Enter):
		return m.submitWIPCommit()
	}
	m.preview.commitErr = ""
	var cmd tea.Cmd
	m.preview.commitInput, cmd = m.preview.commitInput.Update(msg)
	return m, cmd
}

func (m Model) toggleStageSelected() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.mutating {
		return m, nil
	}
	repo := m.repo
	if p.focus == paneChanges {
		rows := p.wipTopRows()
		if p.uSel < 0 || p.uSel >= len(rows) {
			return m, nil
		}
		row := rows[p.uSel]
		if row.IsDir {
			files := leafFiles(row.Files, leafUnstaged)
			if len(files) == 0 {
				return m, nil
			}
			nextFocus := previewPane(-1)
			if len(files) >= len(p.unstaged) {
				nextFocus = paneStaged
			}
			p.mutating = true
			return m, func() tea.Msg {
				return wipStageDoneMsg{focusPane: nextFocus, err: repo.StageFiles(files)}
			}
		}
		f := row.Leaf.File
		nextFocus := previewPane(-1)
		if len(p.unstaged) == 1 {
			nextFocus = paneStaged
		}
		p.mutating = true
		return m, func() tea.Msg {
			err := repo.StageFile(f.Path, f.OldPath)
			return wipStageDoneMsg{focusPane: nextFocus, err: err}
		}
	}
	if p.focus == paneStaged {
		rows := p.wipBottomRows()
		if p.sSel < 0 || p.sSel >= len(rows) {
			return m, nil
		}
		row := rows[p.sSel]
		if row.IsDir {
			files := leafFiles(row.Files, leafStaged)
			if len(files) == 0 {
				return m, nil
			}
			nextFocus := previewPane(-1)
			if len(files) >= len(p.staged) && len(p.committed) == 0 {
				nextFocus = paneChanges
			}
			p.mutating = true
			return m, func() tea.Msg {
				return wipStageDoneMsg{focusPane: nextFocus, err: repo.UnstageFiles(files)}
			}
		}
		if row.Leaf.Kind != leafStaged {
			return m, nil // committed items cannot be unstaged with space
		}
		f := row.Leaf.File
		nextFocus := previewPane(-1)
		if len(p.staged) == 1 && len(p.committed) == 0 {
			nextFocus = paneChanges
		}
		p.mutating = true
		return m, func() tea.Msg {
			err := repo.UnstageFile(f.Path, f.OldPath)
			return wipStageDoneMsg{focusPane: nextFocus, err: err}
		}
	}
	return m, nil
}

func (m Model) toggleStageAll() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.mutating {
		return m, nil
	}
	repo := m.repo
	if len(p.unstaged) > 0 {
		p.mutating = true
		return m, func() tea.Msg {
			return wipStageDoneMsg{focusPane: paneStaged, err: repo.StageAll()}
		}
	}
	if len(p.staged) > 0 {
		p.mutating = true
		return m, func() tea.Msg {
			return wipStageDoneMsg{focusPane: paneChanges, err: repo.UnstageAll()}
		}
	}
	return m, nil
}

func (m Model) onWIPStageDone(msg wipStageDoneMsg) (tea.Model, tea.Cmd) {
	m.preview.mutating = false
	if m.mode != ModePreviewFiles && m.mode != ModePreviewDiff {
		return m, m.loadWIP()
	}
	if msg.err != nil {
		m.preview.err = msg.err.Error()
		return m, nil
	}
	if msg.focusPane >= 0 {
		m.preview.focus = msg.focusPane
		if msg.focusPane == paneChanges || msg.focusPane == paneStaged {
			m.preview.lastListPane = msg.focusPane
		}
	}
	return m, tea.Batch(m.loadPreviewFiles(true), m.loadWIP())
}

func (m Model) submitWIPCommit() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.mutating {
		return m, nil
	}
	if len(p.staged) == 0 {
		p.commitErr = "stage files first with space"
		return m, nil
	}
	subject := strings.TrimSpace(p.commitInput.Value())
	if subject == "" {
		p.commitErr = "commit message cannot be empty"
		return m, nil
	}
	stagedSnap := slices.Clone(p.staged)
	repo := m.repo
	p.mutating = true
	p.commitErr = ""
	return m, func() tea.Msg {
		hash, out, err := repo.Commit(subject)
		return wipCommitDoneMsg{hash: hash, subject: subject, staged: stagedSnap, output: out, err: err}
	}
}

func (m Model) onWIPCommitDone(msg wipCommitDoneMsg) (tea.Model, tea.Cmd) {
	m.preview.mutating = false
	if msg.err != nil {
		if m.mode == ModePreviewFiles || m.mode == ModePreviewDiff {
			m.preview.commitErr = oneLine(msg.err.Error())
		}
		return m, nil
	}
	if m.mode == ModePreviewFiles || m.mode == ModePreviewDiff {
		p := &m.preview
		p.commitInput.SetValue("")
		p.commitInput.Blur()
		p.commitErr = ""
		for _, f := range msg.staged {
			replaced := false
			for i := range p.committed {
				if p.committed[i].File.Path == f.Path {
					p.committed[i] = committedFile{File: f, CommitHash: msg.hash, Subject: msg.subject}
					replaced = true
					break
				}
			}
			if !replaced {
				p.committed = append(p.committed, committedFile{File: f, CommitHash: msg.hash, Subject: msg.subject})
			}
		}
		p.focus = paneStaged
		p.lastListPane = paneStaged
	}
	return m, tea.Batch(m.loadPreviewFiles(true), m.reloadAll())
}

func (m Model) startWIPPush() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.push != nil && p.push.running {
		return m, nil
	}
	if m.fetching {
		p.push = &wipPushState{err: statusFetching}
		return m, nil
	}
	if len(p.staged) > 0 && len(p.committed) == 0 {
		// Helpful guard if the user staged files and hit p before committing
		if _, err := m.repo.PushPlan(); errors.Is(err, git.ErrNothingToPush) {
			p.push = &wipPushState{err: "commit your staged files first (press c), then push with p"}
			return m, nil
		}
	}
	dest := "origin"
	if m.branch != "" {
		dest = "origin/" + m.branch
		if t, ok := m.track[m.branch]; ok && t.Upstream != "" {
			dest = t.Upstream
		}
	}
	p.push = &wipPushState{running: true, dest: dest}
	repo := m.repo
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), git.NetworkTimeout)
		defer cancel()
		plan, err := repo.PushPlan()
		if err != nil {
			return wipPushDoneMsg{err: err}
		}
		logOut, err := repo.PushWithLog(ctx, plan)
		return wipPushDoneMsg{dest: plan.Dest(), log: logOut, err: err}
	}
}

func (m Model) onWIPPushDone(msg wipPushDoneMsg) (tea.Model, tea.Cmd) {
	reload := m.reloadAll()
	if (m.mode != ModePreviewFiles && m.mode != ModePreviewDiff) || m.preview.push == nil {
		return m, reload
	}
	ps := m.preview.push
	ps.running = false
	if msg.dest != "" {
		ps.dest = msg.dest
	}
	if msg.log != "" {
		ps.log = strings.Split(msg.log, "\n")
	}
	if msg.err != nil {
		ps.err = msg.err.Error()
		return m, reload
	}
	ps.err = ""
	if len(ps.log) == 0 {
		ps.log = []string{"Pushed successfully to " + ps.dest}
	}
	m.preview.committed = nil
	return m, reload
}

func (m Model) updateWIPPushModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	ps := m.preview.push
	if ps == nil || ps.running {
		return m, nil
	}
	if key.Matches(msg, keys.Enter) || key.Matches(msg, keys.Space) || key.Matches(msg, keys.Esc) ||
		msg.String() == "o" || msg.String() == "O" {
		if ps.err == "" {
			// Success: OK closes both the modal and // WIP and returns to the graph!
			m.mode = ModeList
			m.preview = previewState{}
			return m, nil
		}
		// Failure: close only the push modal so the user keeps their WIP context.
		m.preview.push = nil
		return m, nil
	}
	return m, nil
}

// wipLeftColumn renders the left half of // WIP: optional 2-line summary,
// Changes quadrant, Staged / Ready-to-push quadrant, and Commit message box.
func (m Model) wipLeftColumn(w, h int) []string {
	p := m.preview
	gray := floatMuted
	hdr, topH, botH, commitH := m.wipLayout(w, h)

	// Tiny height fallback (< 9 lines)
	if botH == 0 {
		if p.focus == paneCommit {
			return renderSubBox("Commit", "", []string{" " + p.commitInput.View()}, -1, w, h, colors.Yellow, colors.Yellow)
		}
		if p.focus == paneStaged {
			lines, sel := m.wipBottomLines(max(w-2, 1), max(h-2, 1))
			return renderSubBox("Staged", "", lines, sel, w, h, colors.Yellow, colors.Yellow)
		}
		lines, sel := m.wipTopLines(max(w-2, 1), max(h-2, 1))
		return renderSubBox("Changes", "", lines, sel, w, h, colors.Yellow, colors.Yellow)
	}

	out := make([]string, 0, h)
	for _, l := range hdr {
		out = append(out, padTo(l, w))
	}

	// 1. Top quadrant: Unstaged Changes
	topTitle := fmt.Sprintf("Changes (%d)", len(p.unstaged))
	topBorder, topTitleCol := colors.Bg5, colors.FgFloat
	if p.focus == paneChanges {
		topBorder, topTitleCol = colors.Yellow, colors.Yellow
	}
	topLines, topSel := m.wipTopLines(max(w-2, 1), max(topH-2, 1))
	if p.focus != paneChanges {
		topSel = -1
	}
	out = append(out, renderSubBox(topTitle, "space add", topLines, topSel, w, topH, topBorder, topTitleCol)...)

	// 2. Bottom quadrant: Staged (git add) + Committed (ready to push)
	var botTitle, botRight string
	botBorder, botTitleCol := colors.Bg5, colors.FgFloat
	switch {
	case len(p.committed) > 0 && len(p.staged) == 0:
		botTitle = fmt.Sprintf("Ready to push (%d)", len(p.committed))
		botRight = "press p"
		botBorder, botTitleCol = committedColor, committedColor
	case len(p.committed) > 0:
		botTitle = fmt.Sprintf("Staged (%d) · Ready (%d)", len(p.staged), len(p.committed))
		botRight = "c / p"
	default:
		botTitle = fmt.Sprintf("Staged (%d)", len(p.staged))
		botRight = "c commit"
	}
	if p.focus == paneStaged {
		botBorder, botTitleCol = colors.Yellow, colors.Yellow
	}
	botLines, botSel := m.wipBottomLines(max(w-2, 1), max(botH-2, 1))
	if p.focus != paneStaged {
		botSel = -1
	}
	out = append(out, renderSubBox(botTitle, botRight, botLines, botSel, w, botH, botBorder, botTitleCol)...)

	// 3. Commit message input box
	comTitle := "Commit message (c)"
	comBorder, comTitleCol := colors.Bg5, colors.FgFloat
	if p.focus == paneCommit {
		comTitle = "Commit message"
		comBorder, comTitleCol = colors.Yellow, colors.Yellow
	}
	p.commitInput.Width = max(w-6, 6)
	var comBody []string
	if p.focus == paneCommit || p.commitInput.Value() != "" {
		comBody = append(comBody, " "+p.commitInput.View())
	} else {
		comBody = append(comBody, gray.Render(" > Press c to write commit message…"))
	}
	if p.commitErr != "" {
		errLine := lipgloss.NewStyle().Foreground(lipgloss.Color(colors.Red)).Render(" " + p.commitErr)
		if commitH >= 4 {
			comBody = append(comBody, errLine)
		} else {
			comBody[0] = errLine
		}
	}
	out = append(out, renderSubBox(comTitle, "", comBody, -1, w, commitH, comBorder, comTitleCol)...)

	for len(out) < h {
		out = append(out, strings.Repeat(" ", max(w, 0)))
	}
	return out[:h]
}

func (m Model) wipTopLines(iw, rows int) ([]string, int) {
	p := m.preview
	gray := floatMuted
	switch {
	case p.loading:
		return []string{gray.Render(" " + m.spinning("loading…"))}, -1
	case p.err != "":
		return []string{" error: " + p.err}, -1
	case len(p.unstaged) == 0:
		return []string{gray.Render(" no unstaged changes")}, -1
	}
	topRows := p.wipTopRows()
	off := visibleOffset(p.uOff, p.uSel, rows, len(topRows))
	lines := make([]string, 0, rows)
	sel := -1
	for i := off; i < min(off+rows, len(topRows)); i++ {
		if i == p.uSel {
			sel = len(lines)
		}
		lines = append(lines, renderTreeRow(topRows[i], iw))
	}
	return lines, sel
}

func (m Model) wipBottomLines(iw, rows int) ([]string, int) {
	p := m.preview
	if p.wipBottomLen() == 0 {
		return []string{floatMuted.Render(" press space on a file to git add")}, -1
	}
	botRows := p.wipBottomRows()
	off := visibleOffset(p.sOff, p.sSel, rows, len(botRows))
	lines := make([]string, 0, rows)
	sel := -1
	for i := off; i < min(off+rows, len(botRows)); i++ {
		if i == p.sSel {
			sel = len(lines)
		}
		lines = append(lines, renderTreeRow(botRows[i], iw))
	}
	return lines, sel
}

// pushModalWindow builds the centered Push progress/log/OK modal rendered over
// the // WIP window.
func (m Model) pushModalWindow() (floatWin, bool) {
	ps := m.preview.push
	if ps == nil {
		return floatWin{}, false
	}
	wrapW := max(min(62, m.width-8), 16)
	var title string
	var content []string

	switch {
	case ps.running:
		title = "Push"
		content = append(content,
			" "+floatBold.Render(m.spinning("Pushing to "+ps.dest+"…"))+" ",
			"",
			floatMuted.Render(" Running git push, please wait… "),
		)
	case ps.err != "":
		title = "Push failed"
		redBold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colors.Red))
		for _, l := range strings.Split(ansi.Wordwrap("✗ "+ps.err, wrapW, ""), "\n") {
			content = append(content, " "+redBold.Render(l)+" ")
		}
		if len(ps.log) > 0 {
			content = append(content, "", floatMuted.Render(" Git output:"))
			limit := min(len(ps.log), 6)
			for _, l := range ps.log[:limit] {
				content = append(content, "  "+ansi.Truncate(l, wrapW, "…")+" ")
			}
		}
		btn := withBg(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colors.Yellow)).Render("  [ OK (Enter) ]  "), colors.Bg5)
		content = append(content, "", " "+btn+" ")
	default:
		title = "Push"
		okStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colors.Green))
		content = append(content, " "+okStyle.Render("✓ Everything is OK — push completed!")+" ")
		if ps.dest != "" {
			content = append(content, floatMuted.Render(" Destination: "+ps.dest+" "))
		}
		if len(ps.log) > 0 {
			content = append(content, "", floatMuted.Render(" Git log:"))
			limit := min(len(ps.log), 8)
			for _, l := range ps.log[:limit] {
				content = append(content, "  "+ansi.Truncate(l, wrapW, "…")+" ")
			}
		}
		btn := withBg(okStyle.Render("  [ OK (Enter) ]  "), colors.Bg5)
		content = append(content, "", " "+btn+" ")
	}

	if avail := m.height - statusLines - 2; avail > 0 && len(content) > avail {
		content = keepFooter(content, avail)
	}
	win, ok := m.fitFloat(title, content, 4)
	if !ok {
		return win, false
	}
	win.body = content[:min(len(content), max(win.h-2, 0))]
	return win, true
}

func (m Model) askWIPDiscardSelected() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.mutating {
		return m, nil
	}
	repo := m.repo
	if p.focus == paneChanges {
		rows := p.wipTopRows()
		if p.uSel < 0 || p.uSel >= len(rows) {
			return m, nil
		}
		row := rows[p.uSel]
		if row.IsDir {
			files := leafFiles(row.Files, leafUnstaged)
			if len(files) == 0 {
				return m, nil
			}
			nextFocus := previewPane(-1)
			if len(files) >= len(p.unstaged) && p.wipBottomLen() > 0 {
				nextFocus = paneStaged
			}
			p.confirm = &wipConfirmState{
				title: "Discard folder changes",
				text:  fmt.Sprintf("Discard/delete unstaged changes to %s in %s/? This cannot be undone.", plural(len(files), "file"), git.SanitizeLine(row.Path)),
				run: func(m Model) (Model, tea.Cmd) {
					m.preview.mutating = true
					return m, func() tea.Msg {
						return wipStageDoneMsg{focusPane: nextFocus, err: repo.DiscardFiles(files, false)}
					}
				},
			}
			return m, nil
		}
		f := row.Leaf.File
		title := "Discard changes"
		text := "Discard unstaged changes to " + git.SanitizeLine(fileLabel(f)) + "?"
		if f.Status == '?' {
			title = "Delete untracked file"
			text = "Delete untracked file " + git.SanitizeLine(f.Path) + "? This cannot be undone."
		}
		nextFocus := previewPane(-1)
		if len(p.unstaged) == 1 && p.wipBottomLen() > 0 {
			nextFocus = paneStaged
		}
		p.confirm = &wipConfirmState{
			title: title,
			text:  text,
			run: func(m Model) (Model, tea.Cmd) {
				m.preview.mutating = true
				return m, func() tea.Msg {
					return wipStageDoneMsg{focusPane: nextFocus, err: repo.DiscardUnstaged(f)}
				}
			},
		}
		return m, nil
	}
	if p.focus == paneStaged {
		rows := p.wipBottomRows()
		if p.sSel < 0 || p.sSel >= len(rows) {
			return m, nil
		}
		row := rows[p.sSel]
		if row.IsDir {
			stagedFiles := leafFiles(row.Files, leafStaged)
			if len(stagedFiles) > 0 {
				nextFocus := previewPane(-1)
				if len(stagedFiles) >= len(p.staged) && len(p.committed) == 0 && len(p.unstaged) > 0 {
					nextFocus = paneChanges
				}
				p.confirm = &wipConfirmState{
					title: "Discard staged folder changes",
					text:  fmt.Sprintf("Discard staged changes to %s in %s/? This cannot be undone.", plural(len(stagedFiles), "file"), git.SanitizeLine(row.Path)),
					run: func(m Model) (Model, tea.Cmd) {
						m.preview.mutating = true
						return m, func() tea.Msg {
							return wipStageDoneMsg{focusPane: nextFocus, err: repo.DiscardFiles(stagedFiles, true)}
						}
					},
				}
				return m, nil
			}
			p.confirm = &wipConfirmState{
				title: "Already committed",
				text:  "These files are already committed locally. Close // WIP and use x → Reset or Revert on the commit graph to undo a commit.",
				info:  true,
			}
			return m, nil
		}
		if row.Leaf.Kind == leafStaged {
			f := row.Leaf.File
			nextFocus := previewPane(-1)
			if len(p.staged) == 1 && len(p.committed) == 0 && len(p.unstaged) > 0 {
				nextFocus = paneChanges
			}
			p.confirm = &wipConfirmState{
				title: "Discard staged changes",
				text:  "Discard staged changes to " + git.SanitizeLine(fileLabel(f)) + "? This cannot be undone.",
				run: func(m Model) (Model, tea.Cmd) {
					m.preview.mutating = true
					return m, func() tea.Msg {
						return wipStageDoneMsg{focusPane: nextFocus, err: repo.DiscardStaged(f)}
					}
				},
			}
			return m, nil
		}
		p.confirm = &wipConfirmState{
			title: "Already committed",
			text:  "This file is already committed locally. Close // WIP and use x → Reset or Revert on the commit graph to undo a commit.",
			info:  true,
		}
		return m, nil
	}
	return m, nil
}

func (m Model) askWIPDiscardAll() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.mutating {
		return m, nil
	}
	total := len(p.files)
	if total == 0 {
		return m, nil
	}
	repo := m.repo
	p.confirm = &wipConfirmState{
		title:   "Discard all changes",
		text:    "Discard ALL uncommitted and untracked changes (" + plural(total, "file") + ")? This cannot be undone.",
		yesOnly: true,
		run: func(m Model) (Model, tea.Cmd) {
			m.preview.mutating = true
			return m, func() tea.Msg {
				return wipStageDoneMsg{focusPane: paneChanges, err: repo.DiscardAll()}
			}
		},
	}
	return m, nil
}

func (m Model) updateWIPConfirmModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	cs := m.preview.confirm
	if cs == nil {
		return m, nil
	}
	if cs.info {
		if key.Matches(msg, keys.Enter) || key.Matches(msg, keys.Space) || key.Matches(msg, keys.Esc) || msg.String() == "n" {
			m.preview.confirm = nil
		}
		return m, nil
	}
	switch {
	case msg.String() == "y", (!cs.yesOnly && key.Matches(msg, keys.Enter)):
		run := cs.run
		m.preview.confirm = nil
		if run != nil {
			return run(m)
		}
	case msg.String() == "n", key.Matches(msg, keys.Esc):
		m.preview.confirm = nil
	}
	return m, nil
}

func (m Model) wipConfirmWindow() (floatWin, bool) {
	cs := m.preview.confirm
	if cs == nil {
		return floatWin{}, false
	}
	wrapW := max(min(dialogWrap, m.width-8), 16)
	var content []string
	for _, l := range strings.Split(ansi.Wordwrap(cs.text, wrapW, ""), "\n") {
		content = append(content, " "+l+" ")
	}
	var foot string
	switch {
	case cs.info:
		foot = " enter/esc close "
	case cs.yesOnly:
		foot = " y yes · n/esc no "
	default:
		foot = " y/enter confirm · n/esc cancel "
	}
	content = append(content, "", floatMuted.Render(foot))
	if avail := m.height - statusLines - 2; avail > 0 && len(content) > avail {
		content = keepFooter(content, avail)
	}
	win, ok := m.fitFloat(cs.title, content, 2)
	if !ok {
		return win, false
	}
	win.body = content[:min(len(content), max(win.h-2, 0))]
	return win, true
}
