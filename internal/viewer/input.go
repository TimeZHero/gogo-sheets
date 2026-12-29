package viewer

import (
	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

// Handle applies one event and reports whether the viewer should close.
func (viewer *Viewer) Handle(event terminal.Event) (quit bool) {
	wasArmed := viewer.quitArmed
	viewer.quitArmed = false
	viewer.status, viewer.statusIsError = "", false

	if event.Kind == terminal.EventKey && (event.Key == terminal.KeyInterrupt || (event.Control && event.Rune == 'q')) {
		return viewer.requestQuit(wasArmed)
	}
	if viewer.tooSmall() {
		return false
	}

	switch {
	case viewer.menu.open:
		viewer.handleMenu(event)
	case event.Kind == terminal.EventMouse:
		viewer.handleMouse(event)
	case event.Kind == terminal.EventPaste:
		viewer.paste(event.Text)
	case viewer.editor.active:
		viewer.handleEditorKey(event)
	default:
		viewer.handleKey(event)
	}

	return false
}

// requestQuit closes at once when nothing would be lost; otherwise it warns
// once and closes when asked again.
func (viewer *Viewer) requestQuit(wasArmed bool) (quit bool) {
	if wasArmed || (!viewer.book.Dirty() && !viewer.editor.active) {
		return true
	}

	viewer.quitArmed = true
	viewer.setStatus("Unsaved changes: Ctrl+S saves, press again to quit without saving", true)

	return false
}

func (viewer *Viewer) setStatus(message string, isError bool) {
	viewer.status, viewer.statusIsError = message, isError
}

func (viewer *Viewer) handleKey(event terminal.Event) {
	page := max(viewer.gridHeight()-1, 1)

	switch event.Key {
	case terminal.KeyRune:
		viewer.handleRune(event)
	case terminal.KeyEnter, terminal.KeyEditCell:
		viewer.startEditing(viewer.activeCell().EditText())
	case terminal.KeyBackspace, terminal.KeyDelete:
		viewer.clearSelection()
	case terminal.KeyUp:
		viewer.moveSelection(-1, 0, event.Shift)
	case terminal.KeyDown:
		viewer.moveSelection(1, 0, event.Shift)
	case terminal.KeyLeft, terminal.KeyBackTab:
		viewer.moveSelection(0, -1, event.Shift && event.Key == terminal.KeyLeft)
	case terminal.KeyRight, terminal.KeyTab:
		viewer.moveSelection(0, 1, event.Shift)
	case terminal.KeyPageUp:
		if event.Control {
			viewer.switchSheet(viewer.sheetIndex - 1)
		} else {
			viewer.moveSelection(-page, 0, event.Shift)
		}
	case terminal.KeyPageDown:
		if event.Control {
			viewer.switchSheet(viewer.sheetIndex + 1)
		} else {
			viewer.moveSelection(page, 0, event.Shift)
		}
	case terminal.KeyHome:
		if event.Control {
			viewer.moveSelection(-viewer.view().rowCount, -viewer.view().columnCount, event.Shift)
		} else {
			viewer.moveSelection(0, -viewer.view().columnCount, event.Shift)
		}
	case terminal.KeyEnd:
		viewer.jumpToRowEnd(event.Shift)
	case terminal.KeyEscape:
		viewer.view().extent = viewer.view().active
	}
}

func (viewer *Viewer) handleRune(event terminal.Event) {
	switch {
	case !event.Control:
		// Typing over a cell replaces what it holds.
		viewer.startEditing("")
		viewer.insertText(string(event.Rune))
	case event.Rune == 's':
		viewer.save()
	case event.Rune == 'z':
		viewer.undo()
	case event.Rune == 'y':
		viewer.redo()
	case event.Rune == 'o':
		viewer.openMenuAtSelection()
	}
}

// moveSelection moves the active cell, or with extend the far corner of the selection.
func (viewer *Viewer) moveSelection(rows int, columns int, extend bool) {
	view := viewer.view()

	moved := view.active
	if extend {
		moved = view.extent
	} else if merge, merged := viewer.sheet().MergeAt(moved); merged {
		// Leave a merged area from the edge that faces the direction of travel.
		if rows > 0 {
			moved.Row = merge.Last.Row
		}
		if columns > 0 {
			moved.Column = merge.Last.Column
		}
	}
	moved.Row = min(max(moved.Row+rows, 0), view.rowCount-1)
	moved.Column = min(max(moved.Column+columns, 0), view.columnCount-1)

	view.extent = moved
	if !extend {
		view.active = viewer.anchorOf(moved)
		view.extent = view.active
	}
	viewer.reveal(moved)
}

// anchorOf is the cell that stands for position: the top-left cell when position is in a merged area.
func (viewer *Viewer) anchorOf(position workbook.Position) workbook.Position {
	if merge, merged := viewer.sheet().MergeAt(position); merged {
		return merge.First
	}

	return position
}

func (viewer *Viewer) jumpToRowEnd(extend bool) {
	view := viewer.view()
	lastColumn := max(viewer.sheet().ColumnCount-1, 0)

	current := view.active
	if extend {
		current = view.extent
	}
	viewer.moveSelection(0, lastColumn-current.Column, extend)
}

// reveal scrolls just enough to put position fully on screen.
func (viewer *Viewer) reveal(position workbook.Position) {
	view := viewer.view()

	if position.Row < view.topRow {
		view.topRow = position.Row
	} else if position.Row >= view.topRow+viewer.gridHeight() {
		view.topRow = position.Row - viewer.gridHeight() + 1
	}

	if position.Column < view.leftColumn {
		view.leftColumn = position.Column
	}
	for view.leftColumn < position.Column {
		viewer.layout()
		if viewer.isFullyVisible(position.Column) {
			break
		}
		view.leftColumn++
	}
	viewer.layout()
}

func (viewer *Viewer) isFullyVisible(column int) bool {
	for _, span := range viewer.spans {
		if span.column == column {
			return span.width == viewer.columnWidth(column)
		}
	}

	return false
}

func (viewer *Viewer) switchSheet(sheetIndex int) {
	if sheetIndex < 0 || sheetIndex >= len(viewer.book.Sheets) || sheetIndex == viewer.sheetIndex {
		return
	}

	viewer.commitEdit()
	viewer.sheetIndex = sheetIndex
	viewer.drag = dragNone
	viewer.layout()
	viewer.logger.Info("sheet switched", "sheet", sheetIndex+1, "sheets", len(viewer.book.Sheets))
}

func (viewer *Viewer) scroll(rows int, columns int) {
	view := viewer.view()
	view.topRow = min(max(view.topRow+rows, 0), max(view.rowCount-viewer.gridHeight(), 0))
	view.leftColumn = min(max(view.leftColumn+columns, 0), view.columnCount-1)
	viewer.layout()
}

func (viewer *Viewer) handleMouse(event terminal.Event) {
	if event.Mouse == terminal.MousePress {
		viewer.commitEdit()
	}

	switch event.Mouse {
	case terminal.MouseWheelUp, terminal.MouseWheelDown:
		direction := 1
		if event.Mouse == terminal.MouseWheelUp {
			direction = -1
		}
		if event.Shift {
			viewer.scroll(0, direction*wheelColumns)
		} else {
			viewer.scroll(direction*wheelRows, 0)
		}
	case terminal.MouseWheelLeft:
		viewer.scroll(0, -wheelColumns)
	case terminal.MouseWheelRight:
		viewer.scroll(0, wheelColumns)
	case terminal.MousePress:
		switch event.Button {
		case terminal.MouseButtonLeft:
			viewer.handlePress(event)
		case terminal.MouseButtonRight:
			viewer.handleRightPress(event)
		}
	case terminal.MouseDrag:
		viewer.handleDrag(event)
	case terminal.MouseRelease:
		viewer.drag = dragNone
	}
}

func (viewer *Viewer) handlePress(event terminal.Event) {
	if viewer.pressScrollbar(event) {
		return
	}

	view := viewer.view()
	gutter := viewer.gutterWidth()
	lastRow, lastColumn := view.rowCount-1, view.columnCount-1

	switch {
	case event.Row == viewer.tabsRow():
		tab, onTab := viewer.tabAt(event.Column)
		switch {
		case !onTab:
		case tab.sheetIndex == newSheetTab:
			viewer.addSheet()
		default:
			viewer.switchSheet(tab.sheetIndex)
			// Rows are never negative, so a tab cannot be mistaken for a cell.
			if viewer.isDoubleClick(workbook.Position{Row: -1, Column: tab.sheetIndex}) {
				viewer.startRenaming()
			}
		}
	case event.Row == headerRow && event.Column < gutter:
		view.active = workbook.Position{}
		view.extent = workbook.Position{Row: lastRow, Column: lastColumn}
	case event.Row == headerRow:
		if span, onDivider := viewer.dividerAt(event.Column); onDivider {
			viewer.drag, viewer.resizeColumn, viewer.resizeLeft = dragResize, span.column, span.left

			return
		}
		column := viewer.columnAt(event.Column)
		if !event.Shift {
			view.active = viewer.anchorOf(workbook.Position{Row: 0, Column: column})
		}
		view.extent = workbook.Position{Row: lastRow, Column: column}
		viewer.drag = dragColumns
	case event.Row >= gridTop && event.Row < gridTop+viewer.gridHeight():
		row := viewer.rowAt(event.Row)
		if event.Column < gutter {
			if !event.Shift {
				view.active = viewer.anchorOf(workbook.Position{Row: row, Column: 0})
			}
			view.extent = workbook.Position{Row: row, Column: lastColumn}
			viewer.drag = dragRows

			return
		}

		position := workbook.Position{Row: row, Column: viewer.columnAt(event.Column)}
		view.extent = position
		if !event.Shift {
			view.active = viewer.anchorOf(position)
			view.extent = view.active
			if viewer.isDoubleClick(view.active) {
				viewer.startEditing(viewer.activeCell().EditText())

				return
			}
		}
		viewer.drag = dragCells
	}
}

func (viewer *Viewer) tabAt(screenColumn int) (tabSpan, bool) {
	for _, tab := range viewer.tabs {
		if screenColumn >= tab.left && screenColumn < tab.left+tab.width {
			return tab, true
		}
	}

	return tabSpan{}, false
}

// handleRightPress opens the menu for what is under the pointer. A press
// outside the selection first moves the selection there, so the menu always
// acts on what the person pointed at.
func (viewer *Viewer) handleRightPress(event terminal.Event) {
	if _, _, onScrollbar := viewer.scrollbarAt(event); onScrollbar {
		return
	}

	view := viewer.view()
	gutter := viewer.gutterWidth()
	lastRow, lastColumn := view.rowCount-1, view.columnCount-1

	switch {
	case event.Row == viewer.tabsRow():
		tab, onTab := viewer.tabAt(event.Column)
		if onTab && tab.sheetIndex != newSheetTab {
			viewer.switchSheet(tab.sheetIndex)
		}
		viewer.openMenu(viewer.sheetMenuItems(), event.Column, event.Row)

		return
	case event.Row == headerRow && event.Column >= gutter:
		column := viewer.columnAt(event.Column)
		if selection := viewer.selection(); column < selection.First.Column || column > selection.Last.Column || selection.Last.Row < lastRow {
			view.active = viewer.anchorOf(workbook.Position{Row: 0, Column: column})
			view.extent = workbook.Position{Row: lastRow, Column: column}
		}
	case event.Row >= gridTop && event.Row < gridTop+viewer.gridHeight() && event.Column < gutter:
		row := viewer.rowAt(event.Row)
		if selection := viewer.selection(); row < selection.First.Row || row > selection.Last.Row || selection.Last.Column < lastColumn {
			view.active = viewer.anchorOf(workbook.Position{Row: row, Column: 0})
			view.extent = workbook.Position{Row: row, Column: lastColumn}
		}
	case event.Row >= gridTop && event.Row < gridTop+viewer.gridHeight():
		position := workbook.Position{Row: viewer.rowAt(event.Row), Column: viewer.columnAt(event.Column)}
		if !viewer.selection().Contains(position) {
			view.active = viewer.anchorOf(position)
			view.extent = view.active
		}
	default:
		return
	}

	viewer.openMenu(append(viewer.cellMenuItems(), viewer.sheetMenuItems()...), event.Column, event.Row)
}

func (viewer *Viewer) handleDrag(event terminal.Event) {
	view := viewer.view()

	if viewer.drag == dragResize {
		view.widths[viewer.resizeColumn] = min(max(event.Column-viewer.resizeLeft, minimumColumnWidth), maximumColumnWidth)
		viewer.layout()

		return
	}
	if viewer.drag == dragScrollRows || viewer.drag == dragScrollColumns {
		viewer.dragScrollbar(event)

		return
	}
	if viewer.drag == dragNone {
		return
	}

	viewer.scrollTowards(event)

	switch viewer.drag {
	case dragCells:
		view.extent = workbook.Position{Row: viewer.rowAt(event.Row), Column: viewer.columnAt(event.Column)}
	case dragRows:
		view.extent.Row = viewer.rowAt(event.Row)
	case dragColumns:
		view.extent.Column = viewer.columnAt(event.Column)
	}
}

// scrollTowards scrolls by one step when a drag leaves the grid, so a selection can grow past the screen.
func (viewer *Viewer) scrollTowards(event terminal.Event) {
	rows, columns := 0, 0

	if viewer.drag != dragColumns {
		if event.Row < gridTop {
			rows = -1
		} else if event.Row >= gridTop+viewer.gridHeight() {
			rows = 1
		}
	}
	if viewer.drag != dragRows {
		if event.Column < viewer.gutterWidth() {
			columns = -1
		} else if event.Column >= viewer.gridWidth()-1 {
			columns = 1
		}
	}

	if rows != 0 || columns != 0 {
		viewer.scroll(rows, columns)
	}
}

func (viewer *Viewer) rowAt(screenRow int) int {
	view := viewer.view()
	line := min(max(screenRow-gridTop, 0), viewer.gridHeight()-1)

	return min(view.topRow+line, view.rowCount-1)
}

// columnAt maps a screen column to a sheet column; a divider belongs to the column on its left.
func (viewer *Viewer) columnAt(screenColumn int) int {
	if len(viewer.spans) == 0 {
		return viewer.view().leftColumn
	}

	for _, span := range viewer.spans {
		if screenColumn <= span.left+span.width {
			return span.column
		}
	}

	return viewer.spans[len(viewer.spans)-1].column
}

func (viewer *Viewer) dividerAt(screenColumn int) (columnSpan, bool) {
	for _, span := range viewer.spans {
		if screenColumn == span.left+span.width {
			return span, true
		}
	}

	return columnSpan{}, false
}
