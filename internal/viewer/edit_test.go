package viewer

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TimeZHero/gogo-sheets/internal/sample"
	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

const summaryTab = 1

// newFileViewer opens the sample from a real file, so it can be saved.
func newFileViewer(test *testing.T) (*Viewer, string) {
	test.Helper()

	filePath := filepath.Join(test.TempDir(), "sample.xlsx")
	file, err := os.Create(filePath)
	if err != nil {
		test.Fatal(err)
	}
	if err := sample.Write(file); err != nil {
		test.Fatal(err)
	}
	if err := file.Close(); err != nil {
		test.Fatal(err)
	}

	book, err := workbook.Open(filePath)
	if err != nil {
		test.Fatal(err)
	}

	viewer := New(book, "sample.xlsx", slog.New(slog.DiscardHandler))
	viewer.Resize(screenWidth, screenHeight)

	return viewer, filePath
}

func typeText(viewer *Viewer, text string) {
	for _, character := range text {
		viewer.Handle(terminal.Event{Kind: terminal.EventKey, Key: terminal.KeyRune, Rune: character})
	}
}

func selectCell(test *testing.T, viewer *Viewer, reference string) {
	test.Helper()

	position, valid := workbook.ParsePosition(reference)
	if !valid {
		test.Fatalf("invalid reference %q", reference)
	}
	viewer.view().active, viewer.view().extent = position, position
}

func display(test *testing.T, viewer *Viewer, reference string) string {
	test.Helper()

	position, _ := workbook.ParsePosition(reference)

	return viewer.sheet().Cells[position].Display
}

func TestTypingReplacesTheCellAndEnterMovesDown(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "B2")

	typeText(viewer, "Acme q")
	frame := viewer.Render()
	expectContains(test, frame.Line(formulaRow), " B2 ", "fx Acme q")
	expectContains(test, frame.Line(gridTop+1), "▐Acme q ")
	if strings.Contains(frame.Line(titleRow), "•") {
		test.Error("nothing changed until the edit is committed")
	}

	viewer.Handle(key(terminal.KeyEnter))
	frame = viewer.Render()
	expectContains(test, frame.Line(titleRow), "sample.xlsx •")
	expectContains(test, frame.Line(formulaRow), " B3 ", "fx Blue Harbor")
	expectContains(test, frame.Line(gridTop+1), "│Acme q              │")
}

func TestEnterEditsWhatTheCellHolds(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "B2")

	viewer.Handle(key(terminal.KeyEnter))
	typeText(viewer, " Ltd")
	viewer.Handle(key(terminal.KeyHome))
	viewer.Handle(key(terminal.KeyDelete))
	typeText(viewer, "n")
	viewer.Handle(key(terminal.KeyEnd))
	viewer.Handle(key(terminal.KeyBackspace))
	viewer.Handle(key(terminal.KeyLeft))
	typeText(viewer, "!")
	viewer.Handle(key(terminal.KeyTab))

	if got := display(test, viewer, "B2"); got != "northwind Traders L!t" {
		test.Errorf("B2 = %q", got)
	}
	expectContains(test, viewer.Render().Line(formulaRow), " C2 ")
}

func TestTheEditorKeepsTheCursorVisibleInANarrowWindow(test *testing.T) {
	viewer, _ := newFileViewer(test)
	viewer.Resize(40, screenHeight)
	selectCell(test, viewer, "B2")

	typeText(viewer, strings.Repeat("abcdefghij", 6))
	line := viewer.Render().Line(gridTop + 1)

	if !strings.HasSuffix(strings.TrimRight(line, " "), "efghij") {
		test.Errorf("the end of the text must be on screen: %q", line)
	}
	if cursor := viewer.Render().StyleAt(38, gridTop+1); cursor != styleEditorCursor {
		test.Errorf("the cursor sits at the right edge of the grid, got %+v", cursor)
	}
}

func TestEscapeAndUnchangedTextLeaveTheCellAlone(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "C2")

	typeText(viewer, "oops")
	viewer.Handle(key(terminal.KeyEscape))
	viewer.Handle(key(terminal.KeyEditCell))
	viewer.Handle(key(terminal.KeyEnter))

	if got := display(test, viewer, "C2"); got != "12/9/2025" || viewer.book.Dirty() {
		test.Errorf("C2 = %q, dirty = %v", got, viewer.book.Dirty())
	}
}

func TestACellKeepsItsFormatWhenEdited(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "E3")

	typeText(viewer, "0.5")
	viewer.Handle(key(terminal.KeyEnter))

	if got := display(test, viewer, "E3"); got != "50.00%" {
		test.Errorf("E3 = %q", got)
	}
}

func TestDoubleClickEditsACell(test *testing.T) {
	viewer, _ := newFileViewer(test)
	moment := time.Date(2026, time.January, 5, 9, 0, 0, 0, time.UTC)
	viewer.now = func() time.Time { return moment }
	column := screenColumn(test, viewer.Render().Line(gridTop+2), "Blue Harbor") + 2

	viewer.Handle(mouse(terminal.MousePress, column, gridTop+2))
	viewer.Handle(mouse(terminal.MouseRelease, column, gridTop+2))
	moment = moment.Add(time.Second)
	viewer.Handle(mouse(terminal.MousePress, column, gridTop+2))
	if viewer.editor.active {
		test.Fatal("two slow clicks are not a double click")
	}

	viewer.Handle(mouse(terminal.MouseRelease, column, gridTop+2))
	moment = moment.Add(200 * time.Millisecond)
	viewer.Handle(mouse(terminal.MousePress, column, gridTop+2))
	if !viewer.editor.active || string(viewer.editor.buffer) != "Blue Harbor" {
		test.Fatalf("editor = %+v", viewer.editor)
	}

	typeText(viewer, " Co")
	viewer.Handle(mouse(terminal.MousePress, column, gridTop+5))
	if got := display(test, viewer, "B3"); got != "Blue Harbor Co" {
		test.Errorf("clicking elsewhere commits the edit, B3 = %q", got)
	}
}

func TestDeleteClearsTheSelectionAndUndoRestoresIt(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "A2")
	viewer.view().extent = workbook.Position{Row: 2, Column: 1}

	viewer.Handle(key(terminal.KeyDelete))
	for _, reference := range []string{"A2", "B2", "A3", "B3"} {
		if got := display(test, viewer, reference); got != "" {
			test.Errorf("%s = %q after clearing", reference, got)
		}
	}

	viewer.Handle(control('z'))
	if display(test, viewer, "A2") != "1001" || display(test, viewer, "B3") != "Blue Harbor" || viewer.book.Dirty() {
		test.Error("one undo restores the whole selection")
	}

	viewer.Handle(control('y'))
	if display(test, viewer, "B3") != "" || !viewer.book.Dirty() {
		test.Error("redo clears it again")
	}

	viewer.Handle(control('z'))
	viewer.Handle(control('z'))
	expectContains(test, viewer.Render().Line(titleRow), "Nothing to undo")
}

func TestPasteFillsCellsFromTheActiveCell(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "K2")

	viewer.Handle(terminal.Event{Kind: terminal.EventPaste, Text: "a\t1\r\nb\t2\r\n"})
	for reference, expected := range map[string]string{"K2": "a", "L2": "1", "K3": "b", "L3": "2"} {
		if got := display(test, viewer, reference); got != expected {
			test.Errorf("%s = %q, want %q", reference, got, expected)
		}
	}
	expectContains(test, viewer.Render().Line(formulaRow), " K2:L3 ")

	viewer.Handle(control('z'))
	if display(test, viewer, "L3") != "" {
		test.Error("a paste is one undo step")
	}

	selectCell(test, viewer, "B2")
	viewer.Handle(key(terminal.KeyEnter))
	viewer.Handle(terminal.Event{Kind: terminal.EventPaste, Text: " and\nSons\x1b[31m"})
	viewer.Handle(key(terminal.KeyEnter))
	if got := display(test, viewer, "B2"); got != "Northwind Traders and Sons [31m" {
		test.Errorf("pasting while editing inserts text, B2 = %q", got)
	}
}

func TestFormulaCellsAreNotEditable(test *testing.T) {
	viewer, _ := newFileViewer(test)
	viewer.switchSheet(summaryTab)
	selectCell(test, viewer, "B13")

	typeText(viewer, "5")
	frame := viewer.Render()
	if viewer.editor.active || viewer.book.Dirty() {
		test.Error("the editor must not open on a formula")
	}
	expectContains(test, frame.Line(titleRow), "Formula cells cannot be edited yet")
	expectContains(test, frame.Line(formulaRow), "fx =B3+B4")

	selectCell(test, viewer, "A13")
	viewer.view().extent = workbook.Position{Row: 12, Column: 1}
	viewer.Handle(key(terminal.KeyBackspace))
	if display(test, viewer, "A13") != "" || display(test, viewer, "B13") != "1,230,047" {
		test.Error("clearing skips formulas and clears the rest")
	}
	expectContains(test, viewer.Render().Line(titleRow), "1 formula cells were left as they are")
}

func TestOutdatedResultsAreMarked(test *testing.T) {
	viewer, _ := newFileViewer(test)
	viewer.switchSheet(summaryTab)
	selectCell(test, viewer, "B3")
	typeText(viewer, "5")
	viewer.Handle(key(terminal.KeyEnter))

	selectCell(test, viewer, "B13")
	frame := viewer.Render()
	line := frame.Line(gridTop + 12)
	style := frame.StyleAt(screenColumn(test, line, "1,230,047"), gridTop+12)
	if !style.Italic || style.Foreground != colorMutedText {
		test.Errorf("a stale result is drawn muted and slanted, got %+v", style)
	}
	expectContains(test, frame.Line(formulaRow), "fx =B3+B4", "outdated")

	fresh := frame.StyleAt(screenColumn(test, frame.Line(gridTop+16), "9"), gridTop+16)
	if fresh.Italic {
		test.Error("a formula that reads nothing edited stays as it was")
	}
}

func TestSavingWritesTheFile(test *testing.T) {
	viewer, filePath := newFileViewer(test)
	selectCell(test, viewer, "B2")
	typeText(viewer, "Saved name")

	viewer.Handle(control('s'))
	frame := viewer.Render()
	expectContains(test, frame.Line(titleRow), "Saved")
	if strings.Contains(frame.Line(titleRow), "•") || viewer.editor.active {
		test.Error("saving commits the edit and clears the unsaved marker")
	}

	saved, err := workbook.Open(filePath)
	if err != nil {
		test.Fatal(err)
	}
	if got := saved.Sheets[0].Cells[workbook.Position{Row: 1, Column: 1}].Display; got != "Saved name" {
		test.Errorf("B2 on disk = %q", got)
	}

	viewer.Handle(control('s'))
	expectContains(test, viewer.Render().Line(titleRow), "Nothing to save")
}

func TestAFailedSaveIsReportedAndKeepsTheEdits(test *testing.T) {
	viewer, filePath := newFileViewer(test)
	selectCell(test, viewer, "B2")
	typeText(viewer, "mine")
	viewer.Handle(key(terminal.KeyEnter))

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filePath, later, later); err != nil {
		test.Fatal(err)
	}

	viewer.Handle(control('s'))
	frame := viewer.Render()
	expectContains(test, frame.Line(titleRow), "sample.xlsx •", "Not saved: the file changed on disk")
	if frame.StyleAt(screenWidth-10, titleRow).Foreground != colorError {
		test.Error("a failure is shown as an error")
	}
}

func TestQuittingWithUnsavedChangesAsksOnce(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "B2")
	typeText(viewer, "x")
	viewer.Handle(key(terminal.KeyEnter))

	if viewer.Handle(control('q')) {
		test.Fatal("the first request must warn, not quit")
	}
	expectContains(test, viewer.Render().Line(titleRow), "Unsaved changes")

	viewer.Handle(key(terminal.KeyDown))
	if viewer.Handle(key(terminal.KeyInterrupt)) {
		test.Error("any other key withdraws the request")
	}
	if !viewer.Handle(key(terminal.KeyInterrupt)) {
		test.Error("asking twice in a row quits")
	}
}

func TestEditingBeyondTheDataGrowsTheGrid(test *testing.T) {
	viewer, _ := newFileViewer(test)
	rows := viewer.view().rowCount
	selectCell(test, viewer, "A1000")

	typeText(viewer, "far")
	viewer.Handle(key(terminal.KeyEnter))

	if viewer.view().rowCount <= rows {
		test.Errorf("row count = %d, want room below the new last row", viewer.view().rowCount)
	}
	expectContains(test, viewer.Render().Line(formulaRow), " A1001 ")
}
