package viewer

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/TimeZHero/gogo-sheets/internal/sample"
	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

const (
	screenWidth  = 160
	screenHeight = 24
)

func newViewer(test *testing.T) *Viewer {
	test.Helper()

	var archive bytes.Buffer
	if err := sample.Write(&archive); err != nil {
		test.Fatal(err)
	}
	book, err := workbook.Read(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if err != nil {
		test.Fatal(err)
	}

	viewer := New(book, "sample.xlsx", slog.New(slog.DiscardHandler))
	viewer.Resize(screenWidth, screenHeight)

	return viewer
}

func mouse(action terminal.MouseAction, column int, row int) terminal.Event {
	return terminal.Event{Kind: terminal.EventMouse, Mouse: action, Column: column, Row: row}
}

func key(pressed terminal.Key) terminal.Event {
	return terminal.Event{Kind: terminal.EventKey, Key: pressed}
}

func control(letter rune) terminal.Event {
	return terminal.Event{Kind: terminal.EventKey, Key: terminal.KeyRune, Rune: letter, Control: true}
}

// screenColumn finds the screen column where text starts on a rendered line.
func screenColumn(test *testing.T, line string, text string) int {
	test.Helper()

	offset := strings.Index(line, text)
	if offset < 0 {
		test.Fatalf("%q is not on line %q", text, line)
	}

	return utf8.RuneCountInString(line[:offset])
}

func expectContains(test *testing.T, line string, expected ...string) {
	test.Helper()

	for _, text := range expected {
		if !strings.Contains(line, text) {
			test.Errorf("line %q lacks %q", strings.TrimRight(line, " "), text)
		}
	}
}

func TestRenderShowsTheSpreadsheetChrome(test *testing.T) {
	viewer := newViewer(test)
	frame := viewer.Render()

	expectContains(test, frame.Line(titleRow), "▦ sample.xlsx", "Ctrl+S save · Ctrl+Q quit")
	expectContains(test, frame.Line(formulaRow), " A1 ", "fx Order")
	expectContains(test, frame.Line(headerRow), "A", "B", "I", "│")
	expectContains(test, frame.Line(gridTop), "  1▐Order   ▌Customer", "Notes")
	expectContains(test, frame.Line(gridTop+1), " 2 ", "1001", "Northwind Traders", "12/9/2025", "€ 149.50", "0.00%", "1,200", "FALSE", "Shipped")
	expectContains(test, frame.Line(viewer.tabsRow()), " Orders ", " Summary ", " Wide ")

	if strings.Contains(frame.Line(viewer.tabsRow()), "Archive") {
		test.Error("hidden sheets must not get a tab")
	}
}

func TestRenderStylesCells(test *testing.T) {
	viewer := newViewer(test)
	frame := viewer.Render()

	header := frame.StyleAt(screenColumn(test, frame.Line(gridTop), "Customer"), gridTop)
	if !header.Bold || header.Background != (terminal.Color{Red: 0x1F, Green: 0x6E, Blue: 0x43}) || header.Foreground != colorSheet {
		test.Errorf("header style = %+v", header)
	}

	warning := frame.StyleAt(screenColumn(test, frame.Line(gridTop+2), "Payment overdue"), gridTop+2)
	if !warning.Italic || warning.Foreground != (terminal.Color{Red: 0xCC}) {
		test.Errorf("warning style = %+v", warning)
	}
}

func TestLongTextRunsOverEmptyNeighbours(test *testing.T) {
	viewer := newViewer(test)

	expectContains(test, viewer.Render().Line(gridTop+1), "First order of the quarter, delivered ahead")
}

func TestNumbersAlignRightAndTextLeft(test *testing.T) {
	viewer := newViewer(test)
	line := viewer.Render().Line(gridTop + 1)

	// Column A is 8 wide after a 4-wide gutter; column B starts after its divider.
	if !strings.HasPrefix(line, "  2     1001│Northwind Traders   │") {
		test.Errorf("line = %q", line[:40])
	}
}

func TestHostileCellTextNeverReachesTheTerminal(test *testing.T) {
	viewer := newViewer(test)
	frame := viewer.Render()

	expectContains(test, frame.Line(gridTop+4), "safe [31m ]0;title  2Jtext tab")

	painted := frame.Encode(terminal.ColorTrue)
	for _, sequence := range []string{"\x1b[31m", "\x1b]0;", "\x07", "\u009b"} {
		if bytes.Contains(painted, []byte(sequence)) {
			test.Errorf("painted frame carries %q", sequence)
		}
	}
}

func TestClickSelectsACell(test *testing.T) {
	viewer := newViewer(test)
	line := viewer.Render().Line(gridTop + 2)

	viewer.Handle(mouse(terminal.MousePress, screenColumn(test, line, "Blue Harbor")+3, gridTop+2))
	viewer.Handle(mouse(terminal.MouseRelease, 0, 0))

	expectContains(test, viewer.Render().Line(formulaRow), " B3 ", "fx Blue Harbor")
}

func TestDragSelectsARangeAndSummarisesIt(test *testing.T) {
	viewer := newViewer(test)
	frame := viewer.Render()
	startColumn := screenColumn(test, frame.Line(gridTop+1), "1,200")
	endColumn := screenColumn(test, frame.Line(gridTop+3), "TRUE")

	viewer.Handle(mouse(terminal.MousePress, startColumn, gridTop+1))
	viewer.Handle(mouse(terminal.MouseDrag, endColumn, gridTop+3))
	viewer.Handle(mouse(terminal.MouseRelease, endColumn, gridTop+3))

	frame = viewer.Render()
	expectContains(test, frame.Line(formulaRow), " F2:G4 ")
	expectContains(test, frame.Line(viewer.tabsRow()), "Sum: 5793", "Avg: 1931", "Count: 6")

	if selected := frame.StyleAt(endColumn, gridTop+2).Background; selected == colorSheet {
		test.Error("selected cells must be tinted")
	}
	if active := frame.StyleAt(startColumn, gridTop+1).Background; active != colorSheet {
		test.Error("the active cell keeps its own background")
	}
}

func TestShiftClickExtendsTheSelection(test *testing.T) {
	viewer := newViewer(test)
	extend := mouse(terminal.MousePress, 40, gridTop+5)
	extend.Shift = true
	viewer.Handle(extend)

	expectContains(test, viewer.Render().Line(formulaRow), " A1:C6 ")
}

func TestHeadersSelectWholeColumnsRowsAndTheSheet(test *testing.T) {
	viewer := newViewer(test)

	viewer.Handle(mouse(terminal.MousePress, 40, headerRow))
	expectContains(test, viewer.Render().Line(formulaRow), " C1:C1000 ")

	viewer.Handle(mouse(terminal.MouseRelease, 0, 0))
	viewer.Handle(mouse(terminal.MousePress, 1, gridTop+3))
	expectContains(test, viewer.Render().Line(formulaRow), " A4:Z4 ")

	viewer.Handle(mouse(terminal.MouseRelease, 0, 0))
	viewer.Handle(mouse(terminal.MousePress, 1, headerRow))
	expectContains(test, viewer.Render().Line(formulaRow), " A1:Z1000 ")
}

func TestWheelScrollsWithoutMovingTheSelection(test *testing.T) {
	viewer := newViewer(test)

	viewer.Handle(mouse(terminal.MouseWheelDown, 10, 10))
	frame := viewer.Render()
	expectContains(test, frame.Line(gridTop), " 4 ", "1003")
	expectContains(test, frame.Line(formulaRow), " A1 ")

	viewer.Handle(mouse(terminal.MouseWheelUp, 10, 10))
	viewer.Handle(mouse(terminal.MouseWheelUp, 10, 10))
	expectContains(test, viewer.Render().Line(gridTop), "  1▐Order")

	viewer.Handle(mouse(terminal.MouseWheelRight, 10, 10))
	if !strings.Contains(viewer.Render().Line(headerRow)[:20], "B") {
		test.Error("the grid did not scroll sideways")
	}
}

func TestClickingATabSwitchesSheet(test *testing.T) {
	viewer := newViewer(test)
	tabs := viewer.Render().Line(viewer.tabsRow())

	viewer.Handle(mouse(terminal.MousePress, screenColumn(test, tabs, "Summary")+2, viewer.tabsRow()))
	frame := viewer.Render()

	expectContains(test, frame.Line(gridTop), "Quarterly summary")
	expectContains(test, frame.Line(gridTop+2), "Revenue", "1,234,568", "right", "mid")

	// The merged title spans A to D: 14 + 12 + 12 + 12 columns and three dividers after a 4-wide gutter.
	title := frame.Line(gridTop)
	if !strings.HasPrefix(title, "  1▐") || screenColumn(test, title, "▌") != 57 {
		test.Errorf("the active markers must frame the merged area: %q", strings.TrimRight(title, " "))
	}
	if strings.Contains(title[:strings.Index(title, "▌")], "│") {
		test.Errorf("a merged area must not show dividers inside: %q", strings.TrimRight(title, " "))
	}
	if titleColumn := screenColumn(test, title, "Quarterly summary"); titleColumn != 22 {
		test.Errorf("the title is centred across the merged area, got column %d", titleColumn)
	}
}

func TestMergedAreasActAsOneCell(test *testing.T) {
	viewer := newViewer(test)
	viewer.switchSheet(1)

	viewer.Handle(mouse(terminal.MousePress, 40, gridTop))
	viewer.Handle(mouse(terminal.MouseRelease, 0, 0))
	expectContains(test, viewer.Render().Line(formulaRow), " A1 ", "fx Quarterly summary")

	viewer.Handle(key(terminal.KeyRight))
	expectContains(test, viewer.Render().Line(formulaRow), " E1 ")

	viewer.Handle(key(terminal.KeyLeft))
	expectContains(test, viewer.Render().Line(formulaRow), " A1 ")
}

func TestDraggingAHeaderDividerResizesTheColumn(test *testing.T) {
	viewer := newViewer(test)
	viewer.Render()
	divider := viewer.spans[3].left + viewer.spans[3].width

	viewer.Handle(mouse(terminal.MousePress, divider, headerRow))
	viewer.Handle(mouse(terminal.MouseDrag, viewer.spans[3].left+4, headerRow))
	viewer.Handle(mouse(terminal.MouseRelease, 0, 0))

	if width := viewer.columnWidth(3); width != 4 {
		test.Fatalf("width = %d", width)
	}
	expectContains(test, viewer.Render().Line(gridTop+1), "│####│")
	expectContains(test, viewer.Render().Line(formulaRow), " A1 ")
}

func TestKeyboardMovesExtendsAndScrolls(test *testing.T) {
	viewer := newViewer(test)

	viewer.Handle(key(terminal.KeyDown))
	viewer.Handle(key(terminal.KeyRight))
	expectContains(test, viewer.Render().Line(formulaRow), " B2 ", "Northwind Traders")

	extend := key(terminal.KeyDown)
	extend.Shift = true
	viewer.Handle(extend)
	expectContains(test, viewer.Render().Line(formulaRow), " B2:B3 ")

	viewer.Handle(key(terminal.KeyEscape))
	viewer.Handle(key(terminal.KeyPageDown))
	frame := viewer.Render()
	expectContains(test, frame.Line(formulaRow), " B21 ")
	expectContains(test, frame.Line(screenHeight-2), " 21 ")

	viewer.Handle(key(terminal.KeyEnd))
	expectContains(test, viewer.Render().Line(formulaRow), " I21 ")

	home := key(terminal.KeyHome)
	home.Control = true
	viewer.Handle(home)
	expectContains(test, viewer.Render().Line(formulaRow), " A1 ")

	nextSheet := key(terminal.KeyPageDown)
	nextSheet.Control = true
	viewer.Handle(nextSheet)
	expectContains(test, viewer.Render().Line(gridTop), "Quarterly summary")
}

func TestKeyboardScrollsSidewaysToRevealTheActiveCell(test *testing.T) {
	viewer := newViewer(test)
	viewer.switchSheet(2)

	for range 30 {
		viewer.Handle(key(terminal.KeyRight))
	}

	frame := viewer.Render()
	expectContains(test, frame.Line(formulaRow), " AE1 ", "fx 31")
	expectContains(test, frame.Line(headerRow), "AE")
	if !viewer.isFullyVisible(30) {
		test.Error("the active column is cut off")
	}
}

func TestQuitKeys(test *testing.T) {
	viewer := newViewer(test)

	if !viewer.Handle(control('q')) {
		test.Error("Ctrl+Q must quit")
	}
	if !viewer.Handle(key(terminal.KeyInterrupt)) {
		test.Error("Ctrl+C must quit")
	}
	if viewer.Handle(key(terminal.KeyDown)) {
		test.Error("arrows must not quit")
	}
}

func TestATinyWindowIsHandled(test *testing.T) {
	viewer := newViewer(test)
	viewer.Resize(10, 3)

	expectContains(test, viewer.Render().Line(0), "Window too")
	viewer.Handle(mouse(terminal.MousePress, 2, 2))
	if !viewer.Handle(key(terminal.KeyInterrupt)) {
		test.Error("Ctrl+C must still quit")
	}
}
