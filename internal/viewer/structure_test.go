package viewer

import (
	"strings"
	"testing"

	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

func rightPress(column int, row int) terminal.Event {
	event := mouse(terminal.MousePress, column, row)
	event.Button = terminal.MouseButtonRight

	return event
}

// pick opens the menu from the keyboard and runs the item with the given label.
func pick(test *testing.T, viewer *Viewer, label string) {
	test.Helper()

	viewer.Handle(control('o'))
	for itemIndex, item := range viewer.menu.items {
		if item.label == label {
			for range itemIndex {
				viewer.Handle(key(terminal.KeyDown))
			}
			viewer.Handle(key(terminal.KeyEnter))

			return
		}
	}
	test.Fatalf("no menu item %q", label)
}

func tabsLine(viewer *Viewer) string {
	return viewer.Render().Line(viewer.tabsRow())
}

func TestTheMenuInsertsAndDeletesRows(test *testing.T) {
	viewer, _ := newFileViewer(test)
	selectCell(test, viewer, "B2")

	viewer.Handle(control('o'))
	frame := viewer.Render()
	expectContains(test, frame.Line(gridTop+2), "┌───")
	expectContains(test, frame.Line(gridTop+3), "│ Insert 1 row above ")
	expectContains(test, frame.Line(gridTop+5), "Delete row 2")
	expectContains(test, frame.Line(gridTop+11), "New sheet")

	viewer.Handle(key(terminal.KeyEscape))
	if viewer.menu.open || viewer.book.Dirty() {
		test.Fatal("Escape must close the menu and change nothing")
	}

	pick(test, viewer, "Insert 1 row above")
	if display(test, viewer, "B2") != "" || display(test, viewer, "B3") != "Northwind Traders" {
		test.Errorf("B2 = %q, B3 = %q", display(test, viewer, "B2"), display(test, viewer, "B3"))
	}

	viewer.view().extent = workbook.Position{Row: 3, Column: 1}
	pick(test, viewer, "Delete rows 2-4")
	if got := display(test, viewer, "A2"); got != "1003" {
		test.Errorf("A2 = %q", got)
	}

	viewer.Handle(control('z'))
	viewer.Handle(control('z'))
	if viewer.book.Dirty() || display(test, viewer, "A2") != "1001" {
		test.Errorf("undo must bring the rows back: A2 = %q", display(test, viewer, "A2"))
	}

	viewer.Handle(control('y'))
	viewer.Handle(control('y'))
	if got := display(test, viewer, "A2"); got != "1003" {
		test.Errorf("after redo A2 = %q", got)
	}
}

func TestRightClickOnAHeaderActsOnThatRowOrColumn(test *testing.T) {
	viewer := newViewer(test)
	frame := viewer.Render()

	viewer.Handle(rightPress(1, gridTop+4))
	if labels := menuLabels(viewer); labels != "Insert 1 row above,Insert 1 row below,Delete row 5,Rename sheet,Delete sheet,New sheet" {
		test.Fatalf("row menu = %s", labels)
	}
	viewer.Handle(mouse(terminal.MousePress, viewer.menu.left+3, viewer.menu.top+3))
	if got := display(test, viewer, "A5"); got != "1005" {
		test.Errorf("A5 = %q, want row 5 deleted", got)
	}

	viewer.Handle(rightPress(screenColumn(test, frame.Line(headerRow), " B "), headerRow))
	if labels := menuLabels(viewer); !strings.HasPrefix(labels, "Insert 1 column left,Insert 1 column right,Delete column B,") {
		test.Fatalf("column menu = %s", labels)
	}
	// A press outside the menu only closes it.
	viewer.Handle(mouse(terminal.MousePress, 100, 20))
	if viewer.menu.open || display(test, viewer, "B1") != "Customer" {
		test.Error("the menu must close without acting")
	}
}

func menuLabels(viewer *Viewer) string {
	var labels []string
	for _, item := range viewer.menu.items {
		labels = append(labels, item.label)
	}

	return strings.Join(labels, ",")
}

func TestColumnsMoveWithTheWidthsThePersonSet(test *testing.T) {
	viewer := newViewer(test)
	viewer.view().widths[3] = 30
	selectCell(test, viewer, "B2")

	pick(test, viewer, "Insert 1 column left")
	if viewer.view().widths[4] != 30 || display(test, viewer, "C1") != "Customer" {
		test.Errorf("widths = %v, C1 = %q", viewer.view().widths, display(test, viewer, "C1"))
	}

	viewer.Handle(control('z'))
	if viewer.view().widths[3] != 30 || display(test, viewer, "B1") != "Customer" {
		test.Errorf("after undo widths = %v", viewer.view().widths)
	}
}

func TestBlockedSheetsExplainWhy(test *testing.T) {
	viewer := newViewer(test)
	viewer.switchSheet(3)

	pick(test, viewer, "Delete row 1")
	expectContains(test, viewer.Render().Line(titleRow), "Not possible: this file has conditional formatting")
	if viewer.book.Dirty() {
		test.Error("nothing may change")
	}
}

func TestTabsCanBeAddedRenamedAndDeleted(test *testing.T) {
	viewer, filePath := newFileViewer(test)

	line := tabsLine(viewer)
	expectContains(test, line, " Orders   Summary   Wide   Rules   + ")
	viewer.Handle(mouse(terminal.MousePress, screenColumn(test, line, " + ")+1, viewer.tabsRow()))
	expectContains(test, tabsLine(viewer), " Rules   Sheet1   + ")
	if viewer.sheetIndex != 4 {
		test.Fatalf("sheet = %d, want the new one", viewer.sheetIndex)
	}
	typeText(viewer, "hello")
	viewer.Handle(key(terminal.KeyEnter))

	// A double click on a tab renames it.
	column := screenColumn(test, tabsLine(viewer), " Summary ") + 2
	viewer.Handle(mouse(terminal.MousePress, column, viewer.tabsRow()))
	viewer.Handle(mouse(terminal.MousePress, column, viewer.tabsRow()))
	if !viewer.editor.renaming {
		test.Fatal("the tab must be in rename mode")
	}
	for range len("Summary") {
		viewer.Handle(key(terminal.KeyBackspace))
	}
	typeText(viewer, "Totals")
	expectContains(test, tabsLine(viewer), " Totals ")
	viewer.Handle(key(terminal.KeyEnter))
	if got := viewer.sheet().Name; got != "Totals" {
		test.Fatalf("name = %q", got)
	}

	viewer.Handle(rightPress(screenColumn(test, tabsLine(viewer), " Wide ")+2, viewer.tabsRow()))
	if labels := menuLabels(viewer); labels != "Rename sheet,Delete sheet,New sheet" {
		test.Fatalf("tab menu = %s", labels)
	}
	viewer.Handle(key(terminal.KeyDown))
	viewer.Handle(key(terminal.KeyEnter))
	expectContains(test, tabsLine(viewer), " Orders   Totals   Rules   Sheet1   + ")

	viewer.Handle(control('z'))
	expectContains(test, tabsLine(viewer), " Totals   Wide   Rules ")
	viewer.Handle(control('y'))

	viewer.Handle(control('s'))
	expectContains(test, viewer.Render().Line(titleRow), "Saved")
	viewer.Handle(control('z'))
	expectContains(test, viewer.Render().Line(titleRow), "Nothing to undo")

	saved, err := workbook.Open(filePath)
	if err != nil {
		test.Fatal(err)
	}
	var names []string
	for _, sheet := range saved.Sheets {
		names = append(names, sheet.Name)
	}
	if got := strings.Join(names, ","); got != "Orders,Totals,Rules,Sheet1" {
		test.Errorf("saved sheets = %s", got)
	}
	if got := saved.Sheets[3].Cells[workbook.Position{}].Display; got != "hello" {
		test.Errorf("new sheet A1 = %q", got)
	}
}

func TestABadSheetNameIsRefused(test *testing.T) {
	viewer := newViewer(test)

	viewer.startRenaming()
	typeText(viewer, "/")
	viewer.Handle(key(terminal.KeyEnter))

	expectContains(test, viewer.Render().Line(titleRow), "A sheet name needs")
	if viewer.sheet().Name != "Orders" || viewer.book.Dirty() {
		test.Error("the name must stay")
	}
}
