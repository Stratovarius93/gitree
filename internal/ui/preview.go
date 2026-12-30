package ui

import (
	"fmt"
	"strings"

	"github.com/Stratovarius93/gitree/internal/colors"
	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Messages of the floating preview. key identifies the previewed row (the
// commit hash, or wipKey); a message that no longer matches is dropped.
type (
	previewFilesMsg struct {
		key      string
		files    []git.FileChange
		unstaged []git.FileChange
		staged   []git.FileChange
		meta     *git.CommitMeta // nil for the working tree or when unreadable
		err      error
		refresh  bool // reload of an open window: keep selection
	}
	previewDiffMsg struct {
		key, path, diff string
		seq             int
		err             error
	}
	previewDebounceMsg struct {
		seq int
	}
)

// wipKey is the preview key of the // WIP row (never a valid commit hash).
const wipKey = "wip"

// Overlay size: spacious split-pane window, clamped to small terminals.
const (
	previewWidthPct  = 92
	previewHeightPct = 86
	previewMinWidth  = 34
	previewMinHeight = 10
	previewSplitMinW = 48
)

// previewPane identifies which quadrant currently holds keyboard focus.
type previewPane int

const (
	paneChanges previewPane = iota // commit file list, or WIP unstaged list (top-left)
	paneStaged                     // WIP staged + committed list (bottom-left)
	paneDiff                       // right-hand live diff viewport
	paneCommit                     // WIP commit message text input
)

// previewState is the floating window over the table (ModePreviewFiles and
// ModePreviewDiff).
type previewState struct {
	key     string // wipKey or the commit hash
	title   string
	commit  *git.Commit     // the previewed commit; nil for the working tree
	labels  []Label         // its branch and tag pills
	lane    int             // its graph column, which colors the pills
	meta    *git.CommitMeta // committer and co-authors, once loaded
	files   []git.FileChange
	sel     int // selected file (commit mode)
	off     int // first visible file (commit mode)
	err     string
	loading bool // the file list is loading

	// WIP quadrant state
	unstaged     []git.FileChange
	staged       []git.FileChange
	committed    []committedFile
	uSel, uOff   int
	sSel, sOff   int
	focus        previewPane
	lastListPane previewPane
	commitInput  textinput.Model
	commitErr    string
	mutating     bool
	push         *wipPushState
	confirm      *wipConfirmState

	collapsed map[string]bool // collapsed directory paths per pane prefix
	flatView  bool            // false: Lazygit directory tree; true: flat path list

	vp          viewport.Model // live diff of the selected file
	diffLoading bool
	diffSeq     int
}

// hash is the commit the preview shows, "" for the working tree.
func (p previewState) hash() string {
	if p.key == wipKey {
		return ""
	}
	return p.key
}

// keepWIPOpen reports whether an open // WIP window has active session state
// (committed files awaiting push, an open modal, or a draft message) and
// must remain open even if WorkingFiles becomes empty.
func (p previewState) keepWIPOpen() bool {
	if p.key != wipKey {
		return false
	}
	return len(p.committed) > 0 || p.push != nil || p.confirm != nil || p.mutating ||
		p.focus == paneCommit || strings.TrimSpace(p.commitInput.Value()) != ""
}

// previewBox is the overlay's outer size and position. ok is false when the
// screen is too small to draw a bordered window at all.
func (m Model) previewBox() (x, y, w, h int, ok bool) {
	avail := max(m.height-statusLines, 0) // the status bar stays visible
	w = max(m.width*previewWidthPct/100, min(m.width, previewMinWidth))
	h = max(avail*previewHeightPct/100, min(avail, previewMinHeight))
	if w < 3 || h < 3 {
		return 0, 0, 0, 0, false
	}
	return (m.width - w) / 2, (avail - h) / 2, w, h, true
}

// previewInner is the area inside the outer border.
func (m Model) previewInner() (w, h int) {
	_, _, bw, bh, _ := m.previewBox()
	return max(bw-2, 1), max(bh-2, 1)
}

// previewColumns splits the inner width into left and right columns (with a
// 1-cell gap between them) when wide enough; on narrow screens split is false.
func (m Model) previewColumns() (leftW, rightW int, split bool) {
	iw, _ := m.previewInner()
	if iw < previewSplitMinW {
		return iw, iw, false
	}
	leftW = min(max(iw*43/100, 22), 56)
	rightW = iw - leftW - 1
	if rightW < 20 {
		return iw, iw, false
	}
	return leftW, rightW, true
}

// previewFooterLines reserves 1 bottom line for contextual key hints when
// tall enough.
func (m Model) previewFooterLines(innerH int) int {
	if innerH >= 6 {
		return 1
	}
	return 0
}

// previewBodyHeight is the height available for the columns above the footer.
func (m Model) previewBodyHeight() int {
	_, ih := m.previewInner()
	return max(ih-m.previewFooterLines(ih), 1)
}

// diffViewportSize is the inner width and height of the diff viewport.
func (m Model) diffViewportSize() (w, h int) {
	_, rightW, split := m.previewColumns()
	bh := m.previewBodyHeight()
	if split {
		if bh >= 3 && rightW >= 4 {
			return max(rightW-2, 1), max(bh-2, 1)
		}
		return max(rightW, 1), max(bh, 1)
	}
	iw, _ := m.previewInner()
	return max(iw, 1), max(bh, 1)
}

// openPreview opens the window on the selected row and loads its files.
func (m Model) openPreview() (tea.Model, tea.Cmd) {
	r := m.Selected()
	if r == nil {
		return m, nil
	}
	title := "// WIP"
	if m.branch != "" {
		title = "// WIP · " + m.branch
	}
	p := previewState{
		key:          wipKey,
		title:        title,
		loading:      true,
		focus:        paneChanges,
		lastListPane: paneChanges,
		commitInput:  newWIPCommitInput(),
		collapsed:    make(map[string]bool),
		diffSeq:      1,
	}
	if r.Commit != nil {
		p.key = r.Commit.Hash
		p.title = shortHash(r.Commit.Hash) + " " + r.Commit.Subject
		c := *r.Commit
		p.commit, p.labels, p.lane = &c, r.Labels, r.Lane
	}
	m.preview = p
	vw, vh := m.diffViewportSize()
	m.preview.vp = viewport.New(vw, vh)
	m.mode = ModePreviewFiles
	return m, m.loadPreviewFiles(false)
}

// loadPreviewFiles loads the file list of the previewed row. refresh marks a
// reload of an open window, which keeps the file selection.
func (m Model) loadPreviewFiles(refresh bool) tea.Cmd {
	repo, hash, k := m.repo, m.preview.hash(), m.preview.key
	return func() tea.Msg {
		var files, unstaged, staged []git.FileChange
		var meta *git.CommitMeta
		var err error
		if hash == "" {
			files, err = repo.WorkingFiles()
			if err != nil && unborn(repo) {
				files, err = nil, nil
			}
			if err == nil {
				unstaged, staged, err = repo.WorkingStatus()
			}
		} else {
			files, err = repo.CommitFiles(hash)
			if cm, merr := repo.CommitMeta(hash); merr == nil {
				meta = &cm
			}
		}
		return previewFilesMsg{
			key:      k,
			files:    files,
			unstaged: unstaged,
			staged:   staged,
			meta:     meta,
			err:      err,
			refresh:  refresh,
		}
	}
}

func shortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

func (m Model) onPreviewFiles(msg previewFilesMsg) (tea.Model, tea.Cmd) {
	if (m.mode != ModePreviewFiles && m.mode != ModePreviewDiff) || msg.key != m.preview.key {
		return m, nil
	}
	p := &m.preview
	p.loading = false
	if msg.meta != nil {
		p.meta = msg.meta
	}
	if msg.err != nil {
		p.err = msg.err.Error()
		return m, nil
	}
	p.err = ""
	p.files = msg.files
	if p.commit == nil {
		p.unstaged = msg.unstaged
		p.staged = msg.staged
		if !msg.refresh && len(p.unstaged) == 0 && p.wipBottomLen() > 0 {
			p.focus = paneStaged
			p.lastListPane = paneStaged
		}
		m.clampWIPSelection()
		return m, m.loadPreviewDiffNow()
	}
	rows := p.commitRows()
	if msg.refresh {
		p.sel = max(min(p.sel, len(rows)-1), 0)
		p.off = visibleOffset(p.off, p.sel, m.previewListRows(), len(rows))
	} else {
		p.sel, p.off = 0, 0
	}
	return m, m.loadPreviewDiffNow()
}

// selectedTreeRow returns the currently active treeRow in whichever list pane
// drives the right-hand diff preview.
func (m Model) selectedTreeRow() (treeRow, bool) {
	p := m.preview
	if p.commit != nil {
		rows := p.commitRows()
		if p.sel < 0 || p.sel >= len(rows) {
			return treeRow{}, false
		}
		return rows[p.sel], true
	}
	pane := p.lastListPane
	if pane != paneChanges && pane != paneStaged {
		pane = paneChanges
	}
	if pane == paneChanges {
		topRows := p.wipTopRows()
		if p.uSel >= 0 && p.uSel < len(topRows) {
			return topRows[p.uSel], true
		}
		if p.wipBottomLen() > 0 {
			pane = paneStaged
		} else {
			return treeRow{}, false
		}
	}
	botRows := p.wipBottomRows()
	if p.sSel >= 0 && p.sSel < len(botRows) {
		return botRows[p.sSel], true
	}
	return treeRow{}, false
}

func targetForTreeRow(row treeRow, commitHash string) (git.DiffTarget, git.FileChange, bool) {
	if !row.IsDir {
		f := row.Leaf.File
		switch row.Leaf.Kind {
		case leafCommit:
			return git.DiffTarget{Hash: commitHash, OldPath: f.OldPath}, f, true
		case leafUnstaged:
			return git.DiffTarget{UnstagedOnly: true, OldPath: f.OldPath}, f, true
		case leafStaged:
			return git.DiffTarget{Staged: true, OldPath: f.OldPath}, f, true
		case leafCommitted:
			return git.DiffTarget{Hash: row.Leaf.CommitHash, OldPath: f.OldPath}, f, true
		}
		return git.DiffTarget{}, git.FileChange{}, false
	}
	added, deleted := sumLeafStats(row.Files)
	f := git.FileChange{Path: row.Path, Added: added, Deleted: deleted}
	if commitHash != "" {
		return git.DiffTarget{Hash: commitHash}, f, true
	}
	for _, l := range row.Files {
		if l.Kind == leafUnstaged {
			return git.DiffTarget{UnstagedOnly: true}, f, true
		}
	}
	for _, l := range row.Files {
		if l.Kind == leafStaged {
			return git.DiffTarget{Staged: true}, f, true
		}
	}
	for _, l := range row.Files {
		if l.CommitHash != "" {
			return git.DiffTarget{Hash: l.CommitHash}, f, true
		}
	}
	return git.DiffTarget{}, git.FileChange{}, false
}

// selectedPreviewTarget identifies what file or folder and git diff target the
// right preview quadrant should display right now.
func (m Model) selectedPreviewTarget() (git.DiffTarget, git.FileChange, bool) {
	row, ok := m.selectedTreeRow()
	if !ok {
		return git.DiffTarget{}, git.FileChange{}, false
	}
	commitHash := ""
	if m.preview.commit != nil {
		commitHash = m.preview.commit.Hash
	}
	return targetForTreeRow(row, commitHash)
}

// loadPreviewDiffNow resets the diff viewport and immediately fetches the diff
// for the currently selected file.
func (m *Model) loadPreviewDiffNow() tea.Cmd {
	m.preview.diffSeq++
	vw, vh := m.diffViewportSize()
	m.preview.vp = viewport.New(vw, vh)
	target, f, ok := m.selectedPreviewTarget()
	if !ok {
		m.preview.diffLoading = false
		m.preview.vp.SetContent(floatMuted.Render(" no file selected"))
		return nil
	}
	m.preview.diffLoading = true
	m.preview.vp.SetContent(" loading…")
	return m.fetchPreviewDiff(m.preview.diffSeq, target, f)
}

// debouncePreviewDiff schedules a debounced diff reload after cursor movement.
func (m *Model) debouncePreviewDiff() tea.Cmd {
	m.preview.diffSeq++
	vw, vh := m.diffViewportSize()
	m.preview.vp = viewport.New(vw, vh)
	_, _, ok := m.selectedPreviewTarget()
	if !ok {
		m.preview.diffLoading = false
		m.preview.vp.SetContent(floatMuted.Render(" no file selected"))
		return nil
	}
	m.preview.diffLoading = true
	m.preview.vp.SetContent(" loading…")
	return after(detailDebounce, previewDebounceMsg{seq: m.preview.diffSeq})
}

func (m Model) onPreviewDebounce(msg previewDebounceMsg) (tea.Model, tea.Cmd) {
	if (m.mode != ModePreviewFiles && m.mode != ModePreviewDiff) || msg.seq != m.preview.diffSeq {
		return m, nil
	}
	target, f, ok := m.selectedPreviewTarget()
	if !ok {
		m.preview.diffLoading = false
		return m, nil
	}
	return m, m.fetchPreviewDiff(msg.seq, target, f)
}

func (m Model) fetchPreviewDiff(seq int, target git.DiffTarget, f git.FileChange) tea.Cmd {
	vw, _ := m.diffViewportSize()
	repo, k := m.repo, m.preview.key
	width := max(vw-1, 1)
	return func() tea.Msg {
		d, err := repo.Diff(target, f.Path, width)
		return previewDiffMsg{key: k, path: f.Path, seq: seq, diff: d, err: err}
	}
}

// resizePreview rebuilds the diff viewport for the new window dimensions and
// reloads the diff formatted to the new width.
func (m *Model) resizePreview() tea.Cmd {
	if m.preview.commit == nil {
		lw, _, _ := m.previewColumns()
		m.preview.commitInput.Width = max(lw-6, 10)
	}
	return m.loadPreviewDiffNow()
}

func (m Model) onPreviewDiff(msg previewDiffMsg) (tea.Model, tea.Cmd) {
	p := &m.preview
	if (m.mode != ModePreviewFiles && m.mode != ModePreviewDiff) || msg.key != p.key || msg.seq == 0 || msg.seq != p.diffSeq {
		return m, nil
	}
	p.diffLoading = false
	if msg.err != nil {
		p.vp.SetContent(" error: " + msg.err.Error())
		return m, nil
	}
	if strings.TrimSpace(msg.diff) == "" {
		p.vp.SetContent(floatMuted.Render(" (no textual diff)"))
		return m, nil
	}
	vw, _ := m.diffViewportSize()
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(msg.diff, "\n"), "\n") {
		lines = append(lines, " "+ansi.Truncate(l, max(vw-1, 1), "…"))
	}
	p.vp.SetContent(strings.Join(lines, "\n"))
	p.vp.GotoTop()
	return m, nil
}

// updatePreview routes keys while the preview window is open.
func (m Model) updatePreview(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.preview.push != nil {
		return m.updateWIPPushModal(msg)
	}
	if m.preview.confirm != nil {
		return m.updateWIPConfirmModal(msg)
	}
	if m.preview.commit == nil && m.preview.focus == paneCommit {
		return m.updateWIPCommitInput(msg)
	}
	if key.Matches(msg, keys.Quit) {
		return m, tea.Quit
	}
	if m.preview.commit == nil {
		return m.updateWIPPreview(msg)
	}
	return m.updateCommitPreview(msg)
}

func isTreeToggleKey(msg tea.KeyMsg) bool {
	s := msg.String()
	return s == "`" || s == "t"
}

func targetLeafAt(rows []treeRow, sel int) (string, treeLeafKind) {
	if sel < 0 || sel >= len(rows) {
		return "", 0
	}
	r := rows[sel]
	if !r.IsDir {
		return r.Path, r.Leaf.Kind
	}
	if len(r.Files) > 0 {
		return r.Files[0].File.Path, r.Files[0].Kind
	}
	return "", 0
}

func (m Model) togglePreviewTreeMode() (tea.Model, tea.Cmd) {
	p := &m.preview
	if p.commit != nil {
		tPath, tKind := targetLeafAt(p.commitRows(), p.sel)
		p.flatView = !p.flatView
		if !p.flatView && tPath != "" {
			p.expandAncestors(collapseCommit, tPath)
		}
		rows := p.commitRows()
		if idx := indexOfTreePath(rows, tPath, false, tKind); idx >= 0 {
			p.sel = idx
		} else {
			p.sel = max(min(p.sel, len(rows)-1), 0)
		}
		p.off = visibleOffset(p.off, p.sel, m.previewListRows(), len(rows))
		return m, m.loadPreviewDiffNow()
	}

	uPath, uKind := targetLeafAt(p.wipTopRows(), p.uSel)
	sPath, sKind := targetLeafAt(p.wipBottomRows(), p.sSel)
	p.flatView = !p.flatView
	if !p.flatView {
		p.expandAncestors(collapseUnstaged, uPath)
		p.expandAncestors(collapseStaged, sPath)
	}
	uRows, sRows := m.wipBoxListRows()
	topRows := p.wipTopRows()
	if idx := indexOfTreePath(topRows, uPath, false, uKind); idx >= 0 {
		p.uSel = idx
	} else {
		p.uSel = max(min(p.uSel, len(topRows)-1), 0)
	}
	p.uOff = visibleOffset(p.uOff, p.uSel, uRows, len(topRows))

	botRows := p.wipBottomRows()
	if idx := indexOfTreePath(botRows, sPath, false, sKind); idx >= 0 {
		p.sSel = idx
	} else {
		p.sSel = max(min(p.sSel, len(botRows)-1), 0)
	}
	p.sOff = visibleOffset(p.sOff, p.sSel, sRows, len(botRows))
	return m, m.loadPreviewDiffNow()
}

func applyTreeNavKey(p *previewState, buildRows func() []treeRow, sel, off *int, listRows int, prefix, keyStr string) (handled, diffChanged bool) {
	if p.flatView {
		return false, false
	}
	rows := buildRows()
	if *sel < 0 || *sel >= len(rows) {
		return false, false
	}
	cur := rows[*sel]
	switch keyStr {
	case "enter":
		if !cur.IsDir {
			return false, false
		}
		p.setCollapsed(prefix, cur.Path, !cur.Collapsed)
		newRows := buildRows()
		if idx := indexOfTreePath(newRows, cur.Path, true, 0); idx >= 0 {
			*sel = idx
		}
		*sel = max(min(*sel, len(newRows)-1), 0)
		*off = visibleOffset(*off, *sel, listRows, len(newRows))
		return true, false
	case "l", "right":
		if cur.IsDir && cur.Collapsed {
			p.setCollapsed(prefix, cur.Path, false)
			newRows := buildRows()
			if idx := indexOfTreePath(newRows, cur.Path, true, 0); idx >= 0 {
				*sel = idx
			}
			*off = visibleOffset(*off, *sel, listRows, len(newRows))
			return true, false
		}
		if cur.IsDir && !cur.Collapsed && *sel+1 < len(rows) {
			*sel++
			*off = visibleOffset(*off, *sel, listRows, len(rows))
			return true, true
		}
		return true, false
	case "h", "left":
		if cur.IsDir && !cur.Collapsed {
			p.setCollapsed(prefix, cur.Path, true)
			newRows := buildRows()
			if idx := indexOfTreePath(newRows, cur.Path, true, 0); idx >= 0 {
				*sel = idx
			}
			*sel = max(min(*sel, len(newRows)-1), 0)
			*off = visibleOffset(*off, *sel, listRows, len(newRows))
			return true, false
		}
		if cur.ParentPath != "" {
			if idx := indexOfTreePath(rows, cur.ParentPath, true, 0); idx >= 0 && idx != *sel {
				*sel = idx
				*off = visibleOffset(*off, *sel, listRows, len(rows))
				return true, true
			}
		}
		return true, false
	}
	return false, false
}

func (m Model) updateCommitPreview(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := &m.preview
	if isTreeToggleKey(msg) {
		return m.togglePreviewTreeMode()
	}
	if p.focus == paneDiff || m.mode == ModePreviewDiff {
		vp := &p.vp
		switch {
		case key.Matches(msg, keys.Esc):
			p.focus = paneChanges
			m.mode = ModePreviewFiles
		case key.Matches(msg, keys.Tab), key.Matches(msg, keys.ShiftTab):
			p.focus = paneChanges
			m.mode = ModePreviewFiles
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

	listRows := m.previewListRows()
	if handled, diffChanged := applyTreeNavKey(p, p.commitRows, &p.sel, &p.off, listRows, collapseCommit, msg.String()); handled {
		if diffChanged {
			return m, m.debouncePreviewDiff()
		}
		return m, nil
	}

	rows := p.commitRows()
	before := p.sel
	switch {
	case key.Matches(msg, keys.Esc):
		m.mode = ModeList
		m.preview = previewState{}
		return m, nil
	case key.Matches(msg, keys.Tab), key.Matches(msg, keys.ShiftTab), key.Matches(msg, keys.Enter), key.Matches(msg, keys.Space):
		if len(rows) > 0 {
			p.focus = paneDiff
		}
		return m, nil
	case key.Matches(msg, keys.Down):
		p.sel++
	case key.Matches(msg, keys.Up):
		p.sel--
	case key.Matches(msg, keys.Top):
		p.sel = 0
	case key.Matches(msg, keys.Bottom):
		p.sel = len(rows) - 1
	case key.Matches(msg, keys.HalfDown):
		p.sel += max(listRows/2, 1)
	case key.Matches(msg, keys.HalfUp):
		p.sel -= max(listRows/2, 1)
	}
	p.sel = max(min(p.sel, len(rows)-1), 0)
	p.off = visibleOffset(p.off, p.sel, listRows, len(rows))
	if p.sel != before {
		return m, m.debouncePreviewDiff()
	}
	return m, nil
}

// visibleOffset keeps sel inside a window of rows lines over n items.
func visibleOffset(off, sel, rows, n int) int {
	if sel < off {
		off = sel
	}
	if sel >= off+rows {
		off = sel - rows + 1
	}
	return max(min(off, n-rows), 0)
}

// statusColor is the color of a file status letter.
func statusColor(s byte) string {
	switch s {
	case 'M':
		return colors.Yellow
	case 'A':
		return colors.Green
	case 'D':
		return colors.Red
	case 'R':
		return colors.Blue
	}
	return colors.Gray
}

// fileLabel is "path" or "old → new" for a renamed file.
func fileLabel(f git.FileChange) string {
	if f.OldPath != "" {
		return f.OldPath + " → " + f.Path
	}
	return f.Path
}

// padTo truncates s to w cells and pads it with spaces to exactly w.
func padTo(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

// commitLeftColumn renders the commit summary header and scrollable file tree.
func (m Model) commitLeftColumn(w, h int) []string {
	p := m.preview
	gray := floatMuted
	lines := make([]string, 0, h)
	lines = append(lines, m.previewHeader(w)...)
	listRows := max(h-len(lines), 1)
	switch {
	case p.loading:
		lines = append(lines, gray.Render(" "+m.spinning("loading…")))
	case p.err != "":
		lines = append(lines, " error: "+p.err)
	case len(p.files) == 0:
		lines = append(lines, gray.Render(" no changes"))
	default:
		rows := p.commitRows()
		off := visibleOffset(p.off, p.sel, listRows, len(rows))
		for i := off; i < min(off+listRows, len(rows)); i++ {
			row := renderTreeRow(rows[i], w)
			if i == p.sel {
				bg := colors.Bg5
				if p.focus == paneDiff {
					bg = colors.DimBg
				}
				row = withBg(row, bg)
			}
			lines = append(lines, row)
		}
	}
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", max(w, 0)))
	}
	return lines[:h]
}

// previewRightColumn renders the right-hand diff preview box.
func (m Model) previewRightColumn(w, h int) []string {
	p := m.preview
	vpLines := strings.Split(p.vp.View(), "\n")
	if p.diffLoading && len(vpLines) > 0 {
		vpLines[0] = " " + m.spinning("loading…")
	}
	if h < 3 || w < 4 {
		out := make([]string, 0, h)
		for i := 0; i < h; i++ {
			l := ""
			if i < len(vpLines) {
				l = vpLines[i]
			}
			out = append(out, padTo(l, w))
		}
		return out
	}
	title := "Preview"
	right := ""
	if target, f, ok := m.selectedPreviewTarget(); ok {
		title = f.Path
		if selRow, rok := m.selectedTreeRow(); rok && selRow.IsDir {
			title = f.Path + "/"
		}
		switch {
		case p.commit == nil && target.Hash != "":
			right = fmt.Sprintf("committed +%d −%d", f.Added, f.Deleted)
		case target.Staged:
			right = fmt.Sprintf("staged +%d −%d", f.Added, f.Deleted)
		default:
			right = fmt.Sprintf("+%d −%d", f.Added, f.Deleted)
		}
	}
	borderHex, titleHex := colors.Bg5, colors.FgFloat
	if p.focus == paneDiff {
		borderHex, titleHex = colors.Yellow, colors.Yellow
	}
	return renderSubBox(title, right, vpLines, -1, w, h, borderHex, titleHex)
}

// previewFooterText renders the single-line contextual hint bar at the bottom.
func (m Model) previewFooterText(iw int) string {
	p := m.preview
	var hint string
	switch {
	case p.commit == nil && p.focus == paneCommit:
		hint = " enter commit · esc back to files"
	case p.commit == nil && p.focus == paneDiff:
		hint = " j/k scroll diff · ctrl+d/u page · tab next pane · c commit · p push · esc back"
	case p.commit == nil:
		hint = " j/k move · enter/h/l fold · space stage · a all · d/D discard · ` tree/flat · tab pane · c commit · p push · esc close"
	case p.focus == paneDiff:
		hint = " j/k scroll diff · ctrl+d/u page · tab/esc back to files"
	default:
		hint = " j/k move · enter/h/l fold · ` tree/flat · tab scroll diff · esc close"
	}
	return floatMuted.Render(ansi.Truncate(hint, iw, "…"))
}

// previewBody renders the full inner area (iw × ih) of the preview window.
func (m Model) previewBody(iw, ih int) []string {
	bh := m.previewBodyHeight()
	foot := m.previewFooterLines(ih)
	leftW, rightW, split := m.previewColumns()

	var body []string
	if !split {
		if m.preview.focus == paneDiff {
			body = m.previewRightColumn(iw, bh)
		} else if m.preview.commit == nil {
			body = m.wipLeftColumn(iw, bh)
		} else {
			body = m.commitLeftColumn(iw, bh)
		}
	} else {
		var left []string
		if m.preview.commit == nil {
			left = m.wipLeftColumn(leftW, bh)
		} else {
			left = m.commitLeftColumn(leftW, bh)
		}
		right := m.previewRightColumn(rightW, bh)
		body = make([]string, 0, bh)
		for i := 0; i < bh; i++ {
			l, r := "", ""
			if i < len(left) {
				l = left[i]
			}
			if i < len(right) {
				r = right[i]
			}
			body = append(body, padTo(l, leftW)+" "+padTo(r, rightW))
		}
	}
	if foot > 0 {
		body = append(body, m.previewFooterText(iw))
	}
	return body
}

func previewTotals(files []git.FileChange) (added, deleted int) {
	for _, f := range files {
		added += f.Added
		deleted += f.Deleted
	}
	return
}

// previewWindow is the floating preview: split file quadrants + live diff.
func (m Model) previewWindow() (floatWin, bool) {
	x, y, w, h, ok := m.previewBox()
	if !ok {
		return floatWin{}, false
	}
	win := floatWin{title: m.preview.title, sel: -1, x: x, y: y, w: w, h: h}
	win.body = m.previewBody(w-2, h-2)
	return win, true
}

// renderSubBox draws an inner rounded quadrant box of exact w × h cells.
func renderSubBox(title, right string, body []string, sel int, w, h int, borderHex, titleHex string) []string {
	if w <= 0 || h <= 0 {
		return nil
	}
	if w < 4 || h < 3 {
		out := make([]string, 0, h)
		for i := 0; i < h; i++ {
			l := ""
			if i < len(body) {
				l = body[i]
			}
			l = padTo(l, w)
			if i == sel {
				l = withBg(l, colors.Bg5)
			}
			out = append(out, l)
		}
		return out
	}
	bd := lipgloss.RoundedBorder()
	bStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(borderHex))
	tStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(titleHex))
	iw := w - 2
	out := make([]string, 0, h)
	out = append(out, subBorderTop(title, right, w, bd, bStyle, tStyle))
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		l = padTo(l, iw)
		if i == sel {
			l = withBg(l, colors.Bg5)
		}
		out = append(out, bStyle.Render(bd.Left)+l+bStyle.Render(bd.Right))
	}
	out = append(out, bStyle.Render(bd.BottomLeft+strings.Repeat(bd.Bottom, iw)+bd.BottomRight))
	return out
}

func subBorderTop(title, right string, w int, bd lipgloss.Border, bStyle, tStyle lipgloss.Style) string {
	inner := w - 2
	if right != "" {
		right = " " + right + " "
		if lipgloss.Width(right)+4 > inner {
			right = ""
		}
	}
	title = ansi.Truncate(" "+title+" ", max(inner-lipgloss.Width(right)-1, 0), "…")
	fill := max(inner-1-lipgloss.Width(title)-lipgloss.Width(right), 0)
	rightRendered := ""
	if right != "" {
		rightRendered = floatMuted.Render(right)
	}
	return bStyle.Render(bd.TopLeft+bd.Top) + tStyle.Render(title) +
		bStyle.Render(strings.Repeat(bd.Top, fill)) + rightRendered + bStyle.Render(bd.TopRight)
}
