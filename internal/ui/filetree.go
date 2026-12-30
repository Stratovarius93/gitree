package ui

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Stratovarius93/gitree/internal/colors"
	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// treeLeafKind distinguishes how a file leaf is styled and acted upon.
type treeLeafKind int

const (
	leafCommit treeLeafKind = iota
	leafUnstaged
	leafStaged
	leafCommitted
)

// treeLeaf is a single changed file attached to the file tree.
type treeLeaf struct {
	File       git.FileChange
	Kind       treeLeafKind
	CommitHash string
	Subject    string
}

// treeRow is one visible row in a file pane (either a collapsible directory
// node or an individual file leaf).
type treeRow struct {
	IsDir      bool
	Path       string     // repo-relative dir path ("lib/features") or file path
	ParentPath string     // compressed parent folder's Path ("" at root)
	Display    string     // compressed folder name ("login/screens") or basename
	Depth      int        // nesting depth (0 for top-level folders/files)
	Collapsed  bool       // true when IsDir and currently collapsed
	Files      []treeLeaf // for IsDir: all descendant leaves under this folder
	Leaf       treeLeaf   // for !IsDir: the file entry
}

// Pane collapse prefixes keep collapsed folder state independent per list pane.
const (
	collapseCommit   = "c:"
	collapseUnstaged = "u:"
	collapseStaged   = "s:"
)

type dirNode struct {
	name     string
	fullPath string
	dirs     map[string]*dirNode
	files    []treeLeaf
}

func newDirNode(name, fullPath string) *dirNode {
	return &dirNode{
		name:     name,
		fullPath: fullPath,
		dirs:     make(map[string]*dirNode),
	}
}

// buildTreeRows builds the visible rows for leaves. When flat is true, each
// leaf becomes a top-level row showing its full path; otherwise directories are
// grouped hierarchically with single-child intermediate folder compression.
func buildTreeRows(leaves []treeLeaf, collapsed map[string]bool, prefix string, flat bool) []treeRow {
	if len(leaves) == 0 {
		return nil
	}
	if flat {
		rows := make([]treeRow, 0, len(leaves))
		for _, l := range leaves {
			rows = append(rows, treeRow{
				Path:    l.File.Path,
				Display: fileLabel(l.File),
				Leaf:    l,
			})
		}
		return rows
	}

	root := newDirNode("", "")
	for _, l := range leaves {
		clean := strings.Trim(filepath.ToSlash(l.File.Path), "/")
		if clean == "" {
			clean = l.File.Path
		}
		parts := strings.Split(clean, "/")
		cur := root
		var curPath string
		for i := 0; i < len(parts)-1; i++ {
			seg := parts[i]
			if curPath == "" {
				curPath = seg
			} else {
				curPath += "/" + seg
			}
			next, ok := cur.dirs[seg]
			if !ok {
				next = newDirNode(seg, curPath)
				cur.dirs[seg] = next
			}
			cur = next
		}
		cur.files = append(cur.files, l)
	}

	compressChildren(root)

	var rows []treeRow
	flattenDirChildren(root, 0, "", collapsed, prefix, &rows)
	return rows
}

// compressChildren merges single-child intermediate folders that have no direct
// files (e.g. lib -> features becomes "lib/features", login -> screens becomes
// "login/screens"), matching Lazygit's compact directory tree.
func compressChildren(n *dirNode) {
	for _, child := range n.dirs {
		for len(child.files) == 0 && len(child.dirs) == 1 {
			var only *dirNode
			for _, grand := range child.dirs {
				only = grand
			}
			child.name = child.name + "/" + only.name
			child.fullPath = only.fullPath
			child.dirs = only.dirs
			child.files = only.files
		}
		compressChildren(child)
	}
}

type dirChildEntry struct {
	sortKey string
	dir     *dirNode
	leaf    treeLeaf
}

func flattenDirChildren(n *dirNode, depth int, parentPath string, collapsed map[string]bool, prefix string, out *[]treeRow) {
	entries := make([]dirChildEntry, 0, len(n.dirs)+len(n.files))
	for _, d := range n.dirs {
		entries = append(entries, dirChildEntry{sortKey: d.name, dir: d})
	}
	for _, f := range n.files {
		base := path.Base(filepath.ToSlash(f.File.Path))
		entries = append(entries, dirChildEntry{sortKey: base, leaf: f})
	}
	slices.SortFunc(entries, func(a, b dirChildEntry) int {
		la, lb := strings.ToLower(a.sortKey), strings.ToLower(b.sortKey)
		if la != lb {
			return strings.Compare(la, lb)
		}
		if a.sortKey != b.sortKey {
			return strings.Compare(a.sortKey, b.sortKey)
		}
		if (a.dir != nil) != (b.dir != nil) {
			if a.dir != nil {
				return -1
			}
			return 1
		}
		if a.dir == nil && b.dir == nil {
			if a.leaf.Kind != b.leaf.Kind {
				return int(a.leaf.Kind - b.leaf.Kind)
			}
		}
		return 0
	})

	for _, e := range entries {
		if e.dir != nil {
			desc := collectLeaves(e.dir)
			isCollapsed := collapsed != nil && collapsed[prefix+e.dir.fullPath]
			*out = append(*out, treeRow{
				IsDir:      true,
				Path:       e.dir.fullPath,
				ParentPath: parentPath,
				Display:    e.dir.name,
				Depth:      depth,
				Collapsed:  isCollapsed,
				Files:      desc,
			})
			if !isCollapsed {
				flattenDirChildren(e.dir, depth+1, e.dir.fullPath, collapsed, prefix, out)
			}
			continue
		}
		*out = append(*out, treeRow{
			Path:       e.leaf.File.Path,
			ParentPath: parentPath,
			Display:    treeFileDisplay(e.leaf.File),
			Depth:      depth,
			Leaf:       e.leaf,
		})
	}
}

func collectLeaves(n *dirNode) []treeLeaf {
	var out []treeLeaf
	var walk func(*dirNode)
	walk = func(cur *dirNode) {
		dirs := make([]*dirNode, 0, len(cur.dirs))
		for _, d := range cur.dirs {
			dirs = append(dirs, d)
		}
		slices.SortFunc(dirs, func(a, b *dirNode) int {
			return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
		})
		out = append(out, cur.files...)
		for _, d := range dirs {
			walk(d)
		}
	}
	walk(n)
	return out
}

// treeFileDisplay formats a file's label inside a directory tree node so its
// basename is always prominent even when renamed across deep paths.
func treeFileDisplay(f git.FileChange) string {
	newSlash := filepath.ToSlash(f.Path)
	base := path.Base(newSlash)
	if f.OldPath == "" {
		return base
	}
	oldSlash := filepath.ToSlash(f.OldPath)
	if path.Dir(oldSlash) == path.Dir(newSlash) {
		return path.Base(oldSlash) + " → " + base
	}
	return base + " ← " + f.OldPath
}

// treeLeavesFromFiles wraps a git.FileChange slice as tree leaves of kind.
func treeLeavesFromFiles(files []git.FileChange, kind treeLeafKind) []treeLeaf {
	if len(files) == 0 {
		return nil
	}
	out := make([]treeLeaf, len(files))
	for i, f := range files {
		out[i] = treeLeaf{File: f, Kind: kind}
	}
	return out
}

// wipBottomLeaves combines staged and committed files into a single leaf list
// for the bottom-left // WIP quadrant.
func (p previewState) wipBottomLeaves() []treeLeaf {
	total := len(p.staged) + len(p.committed)
	if total == 0 {
		return nil
	}
	out := make([]treeLeaf, 0, total)
	for _, f := range p.staged {
		out = append(out, treeLeaf{File: f, Kind: leafStaged})
	}
	for _, cf := range p.committed {
		out = append(out, treeLeaf{
			File:       cf.File,
			Kind:       leafCommitted,
			CommitHash: cf.CommitHash,
			Subject:    cf.Subject,
		})
	}
	return out
}

func (p previewState) commitRows() []treeRow {
	return buildTreeRows(treeLeavesFromFiles(p.files, leafCommit), p.collapsed, collapseCommit, p.flatView)
}

func (p previewState) wipTopRows() []treeRow {
	return buildTreeRows(treeLeavesFromFiles(p.unstaged, leafUnstaged), p.collapsed, collapseUnstaged, p.flatView)
}

func (p previewState) wipBottomRows() []treeRow {
	return buildTreeRows(p.wipBottomLeaves(), p.collapsed, collapseStaged, p.flatView)
}

func (p *previewState) setCollapsed(prefix, dirPath string, val bool) {
	if dirPath == "" {
		return
	}
	if p.collapsed == nil {
		p.collapsed = make(map[string]bool)
	}
	key := prefix + dirPath
	if val {
		p.collapsed[key] = true
	} else {
		delete(p.collapsed, key)
	}
}

func (p *previewState) expandAncestors(prefix, filePath string) {
	if len(p.collapsed) == 0 || filePath == "" {
		return
	}
	clean := strings.Trim(filepath.ToSlash(filePath), "/")
	for dir := path.Dir(clean); dir != "." && dir != "" && dir != "/"; dir = path.Dir(dir) {
		delete(p.collapsed, prefix+dir)
	}
}

// indexOfTreePath finds a matching row index in rows, preferring the exact
// IsDir / Kind match and falling back to any row with the same Path.
func indexOfTreePath(rows []treeRow, targetPath string, isDir bool, kind treeLeafKind) int {
	if targetPath == "" {
		return -1
	}
	for i, r := range rows {
		if r.Path == targetPath && r.IsDir == isDir && (isDir || r.Leaf.Kind == kind) {
			return i
		}
	}
	for i, r := range rows {
		if r.Path == targetPath {
			return i
		}
	}
	return -1
}

// leafFiles extracts the underlying git.FileChange slice from leaves, optionally
// filtered to a specific treeLeafKind (pass -1 to include all).
func leafFiles(leaves []treeLeaf, filterKind treeLeafKind) []git.FileChange {
	var out []git.FileChange
	for _, l := range leaves {
		if filterKind < 0 || l.Kind == filterKind {
			out = append(out, l.File)
		}
	}
	return out
}

func sumLeafStats(leaves []treeLeaf) (added, deleted int) {
	for _, l := range leaves {
		added += l.File.Added
		deleted += l.File.Deleted
	}
	return
}

// renderTreeRow formats one directory or file row to exact width w.
// Root-level files (Depth == 0) keep a 2-space gap after the status icon;
// nested files use a compact 1-space gap to maximize filename visibility.
func renderTreeRow(row treeRow, w int) string {
	if w <= 0 {
		return ""
	}
	indentCols := row.Depth * 2
	if w > 12 {
		indentCols = min(indentCols, max((w-12)/2, 0))
	} else {
		indentCols = 0
	}
	indent := strings.Repeat(" ", indentCols)

	if row.IsDir {
		arrow := "▼"
		if row.Collapsed {
			arrow = "▶"
		}
		dirHex := colors.FgFloat
		if len(row.Files) > 0 {
			allStaged, allCommitted := true, true
			for _, l := range row.Files {
				if l.Kind != leafStaged {
					allStaged = false
				}
				if l.Kind != leafCommitted {
					allCommitted = false
				}
			}
			switch {
			case allCommitted:
				dirHex = committedColor
			case allStaged:
				dirHex = colors.Green
			}
		}
		dirStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(dirHex))
		avail := max(w-(1+indentCols+2)-1, 0)
		if row.Collapsed {
			badge := fmt.Sprintf(" (%d)", len(row.Files))
			if avail > lipgloss.Width(badge)+3 {
				name := ansi.Truncate(row.Display, avail-lipgloss.Width(badge), "…")
				line := " " + indent + dirStyle.Render(arrow+" "+name) + floatMuted.Render(badge)
				return padTo(line, w)
			}
			name := ansi.Truncate(row.Display+badge, avail, "…")
			return padTo(" "+indent+dirStyle.Render(arrow+" "+name), w)
		}
		name := ansi.Truncate(row.Display, avail, "…")
		return padTo(" "+indent+dirStyle.Render(arrow+" "+name), w)
	}

	gap := "  "
	if row.Depth > 0 {
		gap = " "
	}
	avail := max(w-(1+indentCols+1+len(gap))-1, 0)
	label := padTo(row.Display, avail)

	switch row.Leaf.Kind {
	case leafStaged:
		greenBold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colors.Green))
		green := lipgloss.NewStyle().Foreground(lipgloss.Color(colors.Green))
		return padTo(" "+indent+greenBold.Render(string(row.Leaf.File.Status))+gap+green.Render(label)+" ", w)
	case leafCommitted:
		readyBold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(committedColor))
		ready := lipgloss.NewStyle().Foreground(lipgloss.Color(committedColor))
		return padTo(" "+indent+readyBold.Render("✓")+gap+ready.Render(label)+" ", w)
	default:
		letter := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(statusColor(row.Leaf.File.Status))).Render(string(row.Leaf.File.Status))
		return padTo(" "+indent+letter+gap+label+" ", w)
	}
}
