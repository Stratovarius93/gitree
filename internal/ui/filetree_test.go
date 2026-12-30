package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/Stratovarius93/gitree/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildTreeRowsCompressesSingleChildFolders(t *testing.T) {
	files := []git.FileChange{
		{Status: 'M', Path: "analysis_options.yaml"},
		{Status: 'M', Path: "lib/features/checkout/presentation/screens/payment_card_screen.dart"},
		{Status: 'M', Path: "lib/features/checkout/presentation/screens/payment_method_screen.dart"},
		{Status: 'A', Path: "lib/features/checkout/presentation/widgets/summary_card.dart"},
		{Status: 'M', Path: "lib/features/checkout/providers/checkout_provider.dart"},
		{Status: 'M', Path: "lib/features/login/screens/fp_send_code_screen.dart"},
	}
	leaves := treeLeavesFromFiles(files, leafUnstaged)
	rows := buildTreeRows(leaves, nil, collapseUnstaged, false)

	var got []string
	for _, r := range rows {
		prefix := "F:"
		if r.IsDir {
			prefix = "D:"
		}
		got = append(got, prefix+r.Display)
	}
	assert.Equal(t, []string{
		"F:analysis_options.yaml",
		"D:lib/features",
		"D:checkout",
		"D:presentation",
		"D:screens",
		"F:payment_card_screen.dart",
		"F:payment_method_screen.dart",
		"D:widgets",
		"F:summary_card.dart",
		"D:providers",
		"F:checkout_provider.dart",
		"D:login/screens",
		"F:fp_send_code_screen.dart",
	}, got)

	// Verify compressed paths and parent links
	assert.Equal(t, "lib/features", rows[1].Path)
	assert.Len(t, rows[1].Files, 5)
	assert.Equal(t, "lib/features/login/screens", rows[11].Path)
	assert.Equal(t, "lib/features", rows[11].ParentPath)
	assert.Equal(t, "lib/features/login/screens", rows[12].ParentPath)

	// Flat mode shows full paths at depth 0
	flatRows := buildTreeRows(leaves, nil, collapseUnstaged, true)
	require.Len(t, flatRows, len(files))
	assert.False(t, flatRows[1].IsDir)
	assert.Equal(t, "lib/features/checkout/presentation/screens/payment_card_screen.dart", flatRows[1].Display)
}

func TestCommitPreviewTreeCollapseExpandDiffAndFlatToggle(t *testing.T) {
	noDelta(t)
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{
		"lib/features/checkout/presentation/screens/payment_card_screen.dart":   "class CardScreen {}\n",
		"lib/features/checkout/presentation/screens/payment_method_screen.dart": "class MethodScreen {}\n",
		"lib/features/login/screens/fp_send_code_screen.dart":                   "class SendCode {}\n",
	})
	r.Commit("update screens", map[string]string{
		"lib/features/checkout/presentation/screens/payment_card_screen.dart":   "class CardScreen { int v = 2; }\n",
		"lib/features/checkout/presentation/screens/payment_method_screen.dart": "class MethodScreen { int v = 3; }\n",
		"lib/features/login/screens/fp_send_code_screen.dart":                   "class SendCode { bool ok = true; }\n",
	})

	m := press(t, sized(loaded(t, r), 120, 32), "space")
	require.Equal(t, ModePreviewFiles, m.mode)

	v := viewText(m)
	// Full basenames are visible cleanly under compressed directory nodes!
	assert.Contains(t, v, "▼ lib/features")
	assert.Contains(t, v, "▼ checkout/presentation/screens")
	assert.Contains(t, v, "payment_card_screen.dart")
	assert.Contains(t, v, "payment_method_screen.dart")
	assert.Contains(t, v, "▼ login/screens")
	assert.Contains(t, v, "fp_send_code_screen.dart")
	// Initial selection is top folder "lib/features" -> right pane shows combined directory diff!
	assert.Contains(t, v, "lib/features/")
	assert.Contains(t, v, "+class CardScreen { int v = 2; }")
	assert.Contains(t, v, "+class SendCode { bool ok = true; }")
	assertFits(t, m)

	// Move down to "checkout/presentation/screens" and collapse with Enter
	m = press(t, m, "j")
	cur, ok := m.selectedTreeRow()
	require.True(t, ok)
	require.True(t, cur.IsDir)
	assert.Equal(t, "lib/features/checkout/presentation/screens", cur.Path)
	assert.NotContains(t, viewText(m), "+class SendCode { bool ok = true; }", "folder diff scopes to checkout/presentation/screens")

	m = press(t, m, "enter")
	v = viewText(m)
	assert.Contains(t, v, "▶ checkout/presentation/screens")
	assert.Contains(t, v, "(2)")
	assert.NotContains(t, v, "payment_card_screen.dart")

	// Expand with 'l', step into first child file with 'l', then jump back to parent folder with 'h'
	m = press(t, m, "l")
	assert.Contains(t, viewText(m), "payment_card_screen.dart")
	m = press(t, m, "l")
	cur, ok = m.selectedTreeRow()
	require.True(t, ok)
	assert.False(t, cur.IsDir)
	assert.Equal(t, "payment_card_screen.dart", cur.Display)

	// Toggle to flat view with '`' while keeping payment_card_screen.dart selected, then back with 't'
	m = press(t, m, "`")
	assert.True(t, m.preview.flatView)
	cur, ok = m.selectedTreeRow()
	require.True(t, ok)
	assert.Equal(t, "lib/features/checkout/presentation/screens/payment_card_screen.dart", cur.Path)
	assert.NotContains(t, viewText(m), "▼ lib/features")

	m = press(t, m, "t")
	assert.False(t, m.preview.flatView)
	cur, ok = m.selectedTreeRow()
	require.True(t, ok)
	assert.Equal(t, "lib/features/checkout/presentation/screens/payment_card_screen.dart", cur.Path)
	assert.Contains(t, viewText(m), "▼ lib/features")

	// Jump to parent folder with 'h'
	m = press(t, m, "h")
	cur, ok = m.selectedTreeRow()
	require.True(t, ok)
	assert.True(t, cur.IsDir)
	assert.Equal(t, "lib/features/checkout/presentation/screens", cur.Path)
	assertFits(t, m)
}

func TestWIPTreeFolderStageUnstageAndDiscard(t *testing.T) {
	noDelta(t)
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{
		"lib/features/checkout/screens/card.dart":  "class Card {}\n",
		"lib/features/login/screens/send_otp.dart": "class Otp {}\n",
	})

	// Modify card.dart + add untracked method.dart in checkout; modify send_otp.dart in login
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "lib/features/checkout/screens/card.dart"), []byte("class Card { int x = 1; }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "lib/features/checkout/screens/method.dart"), []byte("class Method {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "lib/features/login/screens/send_otp.dart"), []byte("class Otp { int y = 2; }\n"), 0o644))

	m := press(t, sized(loaded(t, r), 130, 34), "space")
	require.Equal(t, ModePreviewFiles, m.mode)
	require.Len(t, m.preview.unstaged, 3)

	// Move cursor to "▼ checkout/screens"
	m = press(t, m, "j")
	cur, ok := m.selectedTreeRow()
	require.True(t, ok)
	require.True(t, cur.IsDir)
	require.Equal(t, "lib/features/checkout/screens", cur.Path)

	// Folder diff in WIP Changes includes both tracked and untracked files under checkout/screens!
	v := viewText(m)
	assert.Contains(t, v, "+class Card { int x = 1; }")
	assert.Contains(t, v, "+class Method {}")
	assert.NotContains(t, v, "+class Otp")

	// Press Space on folder -> stages all 2 files in checkout/screens at once!
	m = press(t, m, "space")
	require.Len(t, m.preview.unstaged, 1)
	assert.Equal(t, "lib/features/login/screens/send_otp.dart", m.preview.unstaged[0].Path)
	require.Len(t, m.preview.staged, 2)

	// Switch to Staged pane and press Space on the staged folder -> unstages both files back to Changes!
	m = press(t, m, "tab")
	require.Equal(t, paneStaged, m.preview.focus)
	cur, ok = m.selectedTreeRow()
	require.True(t, ok)
	require.True(t, cur.IsDir)
	m = press(t, m, "space")
	assert.Empty(t, m.preview.staged)
	require.Len(t, m.preview.unstaged, 3)
	assert.Equal(t, paneChanges, m.preview.focus)

	// Select "▼ checkout/screens" again and press 'd' -> confirm discard folder changes!
	for range len(m.preview.wipTopRows()) {
		if row, rok := m.selectedTreeRow(); rok && row.IsDir && row.Path == "lib/features/checkout/screens" {
			break
		}
		m = press(t, m, "j")
	}
	m = press(t, m, "d")
	require.NotNil(t, m.preview.confirm)
	assert.Contains(t, m.preview.confirm.text, "2 files in lib/features/checkout/screens/")
	assert.Contains(t, viewText(m), "Discard folder changes")
	assert.Contains(t, viewText(m), "lib/features/checkout/screens/?")
	m = press(t, m, "y")

	require.Len(t, m.preview.unstaged, 1)
	assert.Equal(t, "lib/features/login/screens/send_otp.dart", m.preview.unstaged[0].Path)
	_, err := os.Stat(filepath.Join(r.Dir, "lib/features/checkout/screens/method.dart"))
	assert.True(t, os.IsNotExist(err))

	// Verify small terminals fit cleanly with deep tree paths
	for _, sz := range [][2]int{{40, 12}, {20, 6}, {10, 3}, {1, 1}} {
		sm := press(t, sized(m, sz[0], sz[1]), "j")
		assertFits(t, sm)
	}
}
