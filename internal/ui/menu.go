package ui

import (
	"slices"
	"strconv"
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

// MenuAction is what a menu item does.
type MenuAction int

const (
	ActCheckout MenuAction = iota
	ActMerge
	ActCherryPick
	ActCreateBranch
	ActCopyBranch
	ActCopyHash
	ActCopyShortHash
	ActCopyMessage
	ActCopyPRURL
	ActOpenPR
	ActPull
	ActPush
	ActPushPR
	ActSetUpstream
	ActRename
	ActDelete
	ActDeleteLocal
	ActDeleteRemote
	ActDeleteBoth
	ActTag
	ActTagAnnotated
	ActCopyLink
	ActRevert
	ActReset
	ActResetSoft
	ActResetMixed
	ActResetHard
)

// MenuItem is one line of the action menu; Separator items are a rule only.
type MenuItem struct {
	Key       string
	Label     string
	Action    MenuAction
	Separator bool
}

// MenuCtx is what the menus depend on besides the row: the checked-out
// branch ("" when HEAD is detached), origin's web address (nil when it is
// not a known forge) and, for the chosen branch, whether a PR can be opened
// for it (origin is GitHub and it has none) and the remote side it can
// delete ("origin/x"; "" for none). InHistory says the row's commit is in
// HEAD's history, IsHead that it is HEAD itself and Merge that it is a merge
// commit (the branch menu has no commit of its own to ask).
type MenuCtx struct {
	Current   string
	Web       *git.WebRemote
	CanPR     bool
	RemoteDel string
	InHistory bool
	IsHead    bool
	Merge     bool
}

// menuGroups joins the non-empty groups with separators between them.
func menuGroups(groups ...[]MenuItem) []MenuItem {
	var items []MenuItem
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		if len(items) > 0 {
			items = append(items, MenuItem{Separator: true})
		}
		items = append(items, g...)
	}
	return items
}

// tagItems are the tag items of both menus.
func tagItems() []MenuItem {
	return []MenuItem{
		{Key: "t", Label: "Create tag here", Action: ActTag},
		{Key: "T", Label: "Create annotated tag here", Action: ActTagAnnotated},
	}
}

// undoItems are the revert and reset items of both menus: revert when the
// row's commit is in the checked-out branch's history (a merge commit keeps
// its first parent), reset when it is a strict ancestor of HEAD.
func undoItems(merge bool, ctx MenuCtx) []MenuItem {
	if ctx.Current == "" || !ctx.InHistory {
		return nil
	}
	label := "Revert"
	if merge {
		label = "Revert merge (keep first parent)"
	}
	items := []MenuItem{{Key: "v", Label: label, Action: ActRevert}}
	if !ctx.IsHead {
		items = append(items, MenuItem{Key: "s", Label: "Reset " + ctx.Current + " to here", Action: ActReset})
	}
	return items
}

// resetItems are the reset mode chooser.
func resetItems() []MenuItem {
	return []MenuItem{
		{Key: "s", Label: "Soft — keep changes staged", Action: ActResetSoft},
		{Key: "m", Label: "Mixed — keep changes unstaged", Action: ActResetMixed},
		{Key: "h", Label: "Hard — discard changes", Action: ActResetHard},
	}
}

// deleteItems are the Lazygit-style branch deletion submenu items when both
// local and remote options exist.
func deleteItems(l Label, ctx MenuCtx) []MenuItem {
	var items []MenuItem
	if l.Kind == LabelBranch && l.Local {
		label := "Delete local branch " + l.Name
		if l.Name == ctx.Current {
			label += " (checked out)"
		}
		items = append(items, MenuItem{Key: "d", Label: label, Action: ActDeleteLocal})
	}
	if ctx.RemoteDel != "" {
		items = append(items, MenuItem{Key: "D", Label: "Delete remote " + ctx.RemoteDel, Action: ActDeleteRemote})
		if l.Kind == LabelBranch && l.Local && l.Name != ctx.Current {
			items = append(items, MenuItem{Key: "b", Label: "Delete both (" + l.Name + " + " + ctx.RemoteDel + ")", Action: ActDeleteBoth})
		}
	}
	return items
}

// BranchMenu is the menu for branch l. Pull, push and push+PR are offered
// only on the checked-out branch (push+PR when ctx.CanPR); merge only into
// another, checked-out branch; upstream, rename and delete for a local branch
// (with a Lazygit-style submenu when a remote counterpart exists); remote
// delete of ctx.RemoteDel when set (`D`, or `d` on a remote-only label); the
// PR items only when l has a PR.
func BranchMenu(l Label, ctx MenuCtx) []MenuItem {
	local := l.Kind == LabelBranch && l.Local
	current := l.Name == ctx.Current
	var track, pr, manage []MenuItem
	if current {
		track = append(track,
			MenuItem{Key: "p", Label: "Pull (fast-forward)", Action: ActPull},
			MenuItem{Key: "P", Label: "Push", Action: ActPush},
		)
		if ctx.CanPR {
			pr = append(pr, MenuItem{Key: "R", Label: "Push and open PR", Action: ActPushPR})
		}
	}
	if local {
		track = append(track, MenuItem{Key: "U", Label: "Set upstream", Action: ActSetUpstream})
		delLabel := "Delete"
		if ctx.RemoteDel != "" {
			delLabel = "Delete…"
		}
		manage = append(manage,
			MenuItem{Key: "r", Label: "Rename", Action: ActRename},
			MenuItem{Key: "d", Label: delLabel, Action: ActDelete},
		)
	}
	if ctx.RemoteDel != "" {
		k := "D"
		if !local {
			k = "d"
		}
		manage = append(manage, MenuItem{Key: k, Label: "Delete remote " + ctx.RemoteDel, Action: ActDeleteRemote})
	}
	change := []MenuItem{{Key: "c", Label: "Check out", Action: ActCheckout}}
	if ctx.Current != "" && !current {
		change = append(change, MenuItem{Key: "m", Label: "Merge into " + ctx.Current, Action: ActMerge})
	}
	change = append(change, MenuItem{Key: "b", Label: "Create branch here", Action: ActCreateBranch})
	change = append(change, tagItems()...)
	change = append(change, undoItems(ctx.Merge, ctx)...)
	copies := []MenuItem{
		{Key: "y", Label: "Copy branch name", Action: ActCopyBranch},
		{Key: "h", Label: "Copy hash", Action: ActCopyHash},
	}
	if ctx.Web != nil {
		copies = append(copies, MenuItem{Key: "l", Label: "Copy link to commit", Action: ActCopyLink})
	}
	if l.PR != nil {
		n := strconv.Itoa(l.PR.Number)
		copies = append(copies,
			MenuItem{Key: "u", Label: "Copy PR URL #" + n, Action: ActCopyPRURL},
			MenuItem{Key: "o", Label: "Open PR #" + n + " in browser", Action: ActOpenPR},
		)
	}
	return menuGroups(track, change, pr, manage, copies)
}

// CommitMenu is the menu for commit c. With HEAD detached (ctx.Current "")
// there is no branch to cherry-pick onto; merge commits cannot be
// cherry-picked without choosing a parent, so they get no `p` either.
func CommitMenu(c git.Commit, ctx MenuCtx) []MenuItem {
	change := []MenuItem{{Key: "c", Label: "Check out (detached)", Action: ActCheckout}}
	if ctx.Current != "" && len(c.Parents) <= 1 {
		change = append(change, MenuItem{Key: "p", Label: "Cherry-pick onto " + ctx.Current, Action: ActCherryPick})
	}
	change = append(change, MenuItem{Key: "b", Label: "Create branch here", Action: ActCreateBranch})
	change = append(change, tagItems()...)
	change = append(change, undoItems(len(c.Parents) > 1, ctx)...)
	copies := []MenuItem{
		{Key: "y", Label: "Copy hash", Action: ActCopyHash},
		{Key: "Y", Label: "Copy short hash", Action: ActCopyShortHash},
		{Key: "M", Label: "Copy message", Action: ActCopyMessage},
	}
	if ctx.Web != nil {
		copies = append(copies, MenuItem{Key: "l", Label: "Copy link to commit", Action: ActCopyLink})
	}
	return menuGroups(change, copies)
}

// menuState is the open action menu (ModeMenu). With choices set, the row has
// several branches and the menu first asks which one.
type menuState struct {
	title   string
	commit  git.Commit
	label   *Label // the chosen branch; nil for the commit menu
	ctx     MenuCtx
	choices []Label
	items   []MenuItem
	sel     int
	off     int // first visible line when the menu is taller than the terminal
	// checkout: the chooser of the direct `c`; picking a branch asks to
	// check it out instead of opening its menu.
	checkout bool
}

// confirmState is a yes/no question (ModeConfirm); yes runs on y only, so
// the enter that picked a menu item can never also confirm it.
type confirmState struct {
	title string
	text  string
	yes   func(Model) (Model, tea.Cmd)
	quit  bool // the quit question: answerable while an action runs
}

// inputState is a one-line text prompt (ModeInput). submit returns a non-empty
// string to keep the dialog open showing that error.
type inputState struct {
	field       textinput.Model
	title, hint string
	err         string
	submit      func(m Model, value string) (Model, tea.Cmd, string)
}

// branchLabels are the labels of r that the branch menu applies to.
func branchLabels(labels []Label) []Label {
	var out []Label
	for _, l := range labels {
		if l.Kind == LabelBranch || l.Kind == LabelRemote {
			out = append(out, l)
		}
	}
	return out
}

// openMenu opens the action menu for the selected commit row.
func (m Model) openMenu() (tea.Model, tea.Cmd) {
	r := m.Selected()
	if r == nil || r.Commit == nil {
		return m, nil
	}
	if m.acting {
		return m, m.flash("action", statusBusy)
	}
	ctx := MenuCtx{Current: m.branch, Merge: len(r.Commit.Parents) > 1}
	if web, ok := m.repo.Web("origin"); ok {
		ctx.Web = &web
	}
	if ctx.Current != "" {
		in, err := m.repo.InHistory(r.Commit.Hash)
		ctx.InHistory = err == nil && in
		head, err := m.repo.HeadHash()
		ctx.IsHead = err == nil && head == r.Commit.Hash
	}
	m.menu = menuState{commit: *r.Commit, ctx: ctx}
	switch bs := branchLabels(r.Labels); len(bs) {
	case 0:
		m.menu.title = shortHash(r.Commit.Hash) + " " + r.Commit.Subject
		m.menu.items = CommitMenu(*r.Commit, ctx)
		m.menu.sel = checkoutIndex(m.menu.items)
	case 1:
		m.menu.chooseBranch(bs[0], m.labelCtx(ctx, bs[0]))
	default:
		m.menu.title = "Which branch?"
		m.menu.choices = bs
	}
	m.mode = ModeMenu
	return m, nil
}

// labelCtx is ctx completed for branch l: whether a PR can be opened for it
// and the remote side it can delete.
func (m Model) labelCtx(ctx MenuCtx, l Label) MenuCtx {
	ctx.CanPR = ctx.Web != nil && ctx.Web.Host == git.HostGitHub && l.PR == nil
	if remote, branch, ok := m.remoteSide(l); ok {
		ctx.RemoteDel = remote + "/" + branch
	}
	return ctx
}

// remoteSide is the remote branch of label l: the ref itself for a
// remote-only label, the upstream of a local branch when that is a live
// same-named branch on a real remote (even when ahead or behind), or
// origin/<name> when that remote-tracking branch exists.
func (m Model) remoteSide(l Label) (remote, branch string, ok bool) {
	switch {
	case l.Kind == LabelRemote:
		return m.repo.SplitRemoteRef(l.Name)
	case l.Kind == LabelBranch:
		if t, found := m.track[l.Name]; found {
			if t.Gone {
				return "", "", false
			}
			if t.Remote != "" && t.Remote != "." && t.UpstreamBranch == l.Name {
				return t.Remote, t.UpstreamBranch, true
			}
		}
		if m.repo != nil && m.repo.RemoteBranchExists("origin/"+l.Name) {
			return "origin", l.Name, true
		}
	}
	return "", "", false
}

func (s *menuState) chooseBranch(l Label, ctx MenuCtx) {
	s.label = &l
	s.title = l.Name
	s.choices = nil
	s.ctx = ctx
	s.items = BranchMenu(l, ctx)
	s.sel, s.off = checkoutIndex(s.items), 0
}

// checkoutIndex is where the highlight starts: on Check out, so `x enter`
// checks out whatever items come before it.
func checkoutIndex(items []MenuItem) int {
	for i, it := range items {
		if !it.Separator && it.Action == ActCheckout {
			return i
		}
	}
	return 0
}

// menuLen is the number of selectable lines (choices or items).
func (s menuState) menuLen() int {
	if s.choices != nil {
		return len(s.choices)
	}
	return len(s.items)
}

// reveal moves off so the highlight is inside a window of vis lines.
func (s *menuState) reveal(vis int) {
	vis = max(vis, 1)
	s.off = max(min(s.off, s.sel), s.sel-vis+1)
	s.off = max(min(s.off, s.menuLen()-vis), 0)
}

// menuRows is how many item lines fit in the menu: the window minus the
// " esc close" hint.
func (m Model) menuRows() int {
	return max(m.height-statusLines-2-1, 1)
}

// step moves the highlight by dir, skipping separators.
func (s *menuState) step(dir int) {
	n := s.menuLen()
	for i := s.sel + dir; i >= 0 && i < n; i += dir {
		if s.choices != nil || !s.items[i].Separator {
			s.sel = i
			return
		}
	}
}

func (m Model) updateMenu(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.Type == tea.KeyCtrlC:
		return m, tea.Quit
	case key.Matches(msg, keys.Esc):
		m.mode = ModeList
		return m, nil
	case key.Matches(msg, keys.Down):
		m.menu.step(1)
		m.menu.reveal(m.menuRows())
		return m, nil
	case key.Matches(msg, keys.Up):
		m.menu.step(-1)
		m.menu.reveal(m.menuRows())
		return m, nil
	}
	if m.menu.choices != nil {
		i := -1
		if key.Matches(msg, keys.Enter) {
			i = m.menu.sel
		} else if n, err := strconv.Atoi(msg.String()); err == nil {
			i = n - 1
		}
		if i >= 0 && i < len(m.menu.choices) {
			if m.menu.checkout {
				m.mode = ModeList
				l := m.menu.choices[i]
				return m.askCheckout(m.menu.commit, &l)
			}
			m.menu.chooseBranch(m.menu.choices[i], m.labelCtx(m.menu.ctx, m.menu.choices[i]))
		}
		return m, nil
	}
	for i, it := range m.menu.items {
		if it.Separator {
			continue
		}
		if msg.String() == it.Key || (key.Matches(msg, keys.Enter) && i == m.menu.sel) {
			m.mode = ModeList
			return m.runMenuItem(it)
		}
	}
	return m, nil
}

// askConfirm opens a yes/no question.
func (m Model) askConfirm(title, text string, yes func(Model) (Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	m.confirm = confirmState{title: title, text: text, yes: yes}
	m.mode = ModeConfirm
	return m, nil
}

func (m Model) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.Type == tea.KeyCtrlC:
		return m, tea.Quit
	case msg.String() == "y":
		m.mode = ModeList
		if m.acting && !m.confirm.quit {
			return m, m.flash("action", statusBusy)
		}
		return m.confirm.yes(m)
	case msg.String() == "n", key.Matches(msg, keys.Esc):
		m.mode = ModeList
	}
	return m, nil
}

// openInput opens a one-line prompt pre-filled with value (cursor at its end).
func (m Model) openInput(title, prompt, value, hint string, submit func(Model, string) (Model, tea.Cmd, string)) (tea.Model, tea.Cmd) {
	ti := textinput.New()
	ti.Prompt = prompt
	ti.Cursor.SetMode(cursor.CursorStatic)
	ti.Width = 40
	ti.SetValue(value)
	ti.CursorEnd()
	ti.Focus()
	m.input = inputState{field: ti, title: title, hint: hint, submit: submit}
	m.mode = ModeInput
	return m, nil
}

func (m Model) updateInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.Type == tea.KeyCtrlC:
		return m, tea.Quit
	case key.Matches(msg, keys.Esc):
		m.mode = ModeList
		return m, nil
	case key.Matches(msg, keys.Enter):
		submit := m.input.submit
		m.mode = ModeList
		nm, cmd, errText := submit(m, m.input.field.Value())
		if errText != "" {
			nm.mode = ModeInput
			nm.input.err = errText
			return nm, nil
		}
		return nm, cmd
	}
	m.input.err = ""
	var cmd tea.Cmd
	m.input.field, cmd = m.input.field.Update(msg)
	return m, cmd
}

// keepFooter shortens content to at most n lines on a short terminal. The
// last line (the key hint) and the last body line (the question) are kept;
// blank lines go first, then earlier body lines.
func keepFooter(content []string, n int) []string {
	if n < 1 || len(content) <= n {
		return content
	}
	footer := content[len(content)-1]
	var body []string
	for _, l := range content[:len(content)-1] {
		if l != "" {
			body = append(body, l)
		}
	}
	keep := min(len(body), n-1)
	return append(slices.Clone(body[len(body)-keep:]), footer)
}

// dialogWrap is the widest a dialog's text gets before wrapping.
const dialogWrap = 56

// dialogWindow is the open menu, confirmation or input, sized to its content.
func (m Model) dialogWindow() (floatWin, bool) {
	gray := floatMuted
	keyStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colors.Yellow))
	wrapW := max(min(dialogWrap, m.width-6), 10)
	var title string
	var content []string
	sel := -1
	switch m.mode {
	case ModeMenu:
		title = m.menu.title
		sel = m.menu.sel
		if m.menu.choices != nil {
			for i, l := range m.menu.choices {
				content = append(content, " "+keyStyle.Render(strconv.Itoa(i+1))+"  "+l.Name+" ")
			}
		} else {
			wide := 0
			for _, it := range m.menu.items {
				wide = max(wide, lipgloss.Width(it.Label)+4)
			}
			for _, it := range m.menu.items {
				if it.Separator {
					content = append(content, " "+lipgloss.NewStyle().Foreground(lipgloss.Color(colors.Bg5)).Render(strings.Repeat("─", wide))+" ")
					continue
				}
				content = append(content, " "+keyStyle.Render(padTo(it.Key, 1))+"  "+it.Label+" ")
			}
		}
		if vis := m.menuRows(); len(content) > vis {
			ms := m.menu
			ms.reveal(vis)
			content = content[ms.off : ms.off+vis]
			sel -= ms.off
		}
		content = append(content, gray.Render(" esc close"))
	case ModeConfirm:
		title = m.confirm.title
		for _, l := range strings.Split(ansi.Wordwrap(m.confirm.text, wrapW, ""), "\n") {
			content = append(content, " "+l+" ")
		}
		content = append(content, "", gray.Render(" y yes · n/esc no "))
	case ModeNotice:
		title = m.notice.title
		content = m.noticeContent(wrapW, m.height-statusLines-2)
	case ModeInput:
		title = m.input.title
		content = append(content, " "+m.input.field.View()+" ")
		if m.input.err != "" {
			content = append(content, " "+lipgloss.NewStyle().Foreground(lipgloss.Color(colors.Red)).Render(m.input.err))
		}
		content = append(content, "", gray.Render(m.input.hint))
	default:
		return floatWin{}, false
	}
	switch n := m.height - statusLines - 2; {
	case m.mode == ModeInput && n == 1:
		content = content[:1] // the name field matters more than its hint
	case m.mode == ModeConfirm || m.mode == ModeInput:
		content = keepFooter(content, n)
	}
	win, ok := m.fitFloat(title, content, 2)
	if !ok {
		return win, false
	}
	win.body, win.sel = content[:win.h-2], sel
	return win, true
}
