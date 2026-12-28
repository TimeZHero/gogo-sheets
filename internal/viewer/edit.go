package viewer

import (
	"errors"
	"fmt"
	"strings"

	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

func (viewer *Viewer) activeCell() workbook.Cell {
	return viewer.sheet().Cells[viewer.view().active]
}

// isDoubleClick reports a second press on the same cell shortly after the first.
func (viewer *Viewer) isDoubleClick(position workbook.Position) bool {
	pressed := click{sheetIndex: viewer.sheetIndex, position: position, at: viewer.now()}
	previous := viewer.lastClick
	viewer.lastClick = pressed

	return previous.sheetIndex == pressed.sheetIndex && previous.position == pressed.position &&
		pressed.at.Sub(previous.at) <= doubleClickInterval
}

// startEditing opens the editor on the active cell with initial as its text.
func (viewer *Viewer) startEditing(initial string) {
	if viewer.activeCell().HasFormula {
		viewer.setStatus(sentence(workbook.ErrFormulaCell), true)

		return
	}

	viewer.view().extent = viewer.view().active
	viewer.reveal(viewer.view().active)
	viewer.editor = editor{active: true, initial: initial, buffer: []rune(initial), cursor: len([]rune(initial))}
}

// startRenaming opens the editor on the current sheet's tab.
func (viewer *Viewer) startRenaming() {
	viewer.commitEdit()
	name := viewer.sheet().Name
	viewer.editor = editor{active: true, renaming: true, initial: name, buffer: []rune(name), cursor: len([]rune(name))}
}

func (viewer *Viewer) cancelEdit() {
	viewer.editor = editor{}
}

// commitEdit stores the typed text in the active cell. Text left as it was
// changes nothing, so opening and closing the editor never alters a cell.
func (viewer *Viewer) commitEdit() {
	if !viewer.editor.active {
		return
	}

	typed := string(viewer.editor.buffer)
	unchanged, renaming := typed == viewer.editor.initial, viewer.editor.renaming
	viewer.editor = editor{}
	if unchanged {
		return
	}
	if renaming {
		viewer.renameSheet(typed)

		return
	}

	change, err := viewer.book.Edit(viewer.sheetIndex, viewer.view().active, typed)
	if err != nil {
		viewer.setStatus(sentence(err), true)

		return
	}
	viewer.record([]workbook.Change{change})
}

// record makes a group of changes one undo step and refreshes what depends on the cells.
func (viewer *Viewer) record(changes []workbook.Change) {
	if len(changes) == 0 {
		return
	}

	viewer.push(step{changes: changes})
}

func (viewer *Viewer) push(action step) {
	viewer.undoSteps = append(viewer.undoSteps, action)
	viewer.redoSteps = nil
	viewer.afterChange()
}

func (viewer *Viewer) afterChange() {
	viewer.book.RefreshStale()

	for sheetIndex, sheet := range viewer.book.Sheets {
		view := &viewer.views[sheetIndex]
		view.summarised = false
		view.rowCount = min(max(view.rowCount, sheet.RowCount+spareRows), workbook.MaximumRows)
		view.columnCount = min(max(view.columnCount, sheet.ColumnCount+spareColumns), workbook.MaximumColumns)
	}
	viewer.layout()
}

func (viewer *Viewer) handleEditorKey(event terminal.Event) {
	editing := &viewer.editor
	// A sheet name has no next cell to move to.
	move := func(rows int, columns int) {
		renaming := editing.renaming
		viewer.commitEdit()
		if !renaming {
			viewer.moveSelection(rows, columns, false)
		}
	}

	switch event.Key {
	case terminal.KeyRune:
		if !event.Control {
			viewer.insertText(string(event.Rune))
		} else if event.Rune == 's' {
			viewer.save()
		}
	case terminal.KeyBackspace:
		if editing.cursor > 0 {
			editing.buffer = append(editing.buffer[:editing.cursor-1], editing.buffer[editing.cursor:]...)
			editing.cursor--
		}
	case terminal.KeyDelete:
		if editing.cursor < len(editing.buffer) {
			editing.buffer = append(editing.buffer[:editing.cursor], editing.buffer[editing.cursor+1:]...)
		}
	case terminal.KeyLeft:
		editing.cursor = max(editing.cursor-1, 0)
	case terminal.KeyRight:
		editing.cursor = min(editing.cursor+1, len(editing.buffer))
	case terminal.KeyHome:
		editing.cursor = 0
	case terminal.KeyEnd:
		editing.cursor = len(editing.buffer)
	case terminal.KeyEscape:
		viewer.cancelEdit()
	case terminal.KeyEnter, terminal.KeyDown:
		move(1, 0)
	case terminal.KeyUp:
		move(-1, 0)
	case terminal.KeyTab:
		move(0, 1)
	case terminal.KeyBackTab:
		move(0, -1)
	}
}

func (viewer *Viewer) insertText(text string) {
	editing := &viewer.editor
	inserted := []rune(terminal.Sanitize(text))

	buffer := make([]rune, 0, len(editing.buffer)+len(inserted))
	buffer = append(buffer, editing.buffer[:editing.cursor]...)
	buffer = append(buffer, inserted...)
	editing.buffer = append(buffer, editing.buffer[editing.cursor:]...)
	editing.cursor += len(inserted)
}

// clearSelection empties every cell of the selection as one undo step.
func (viewer *Viewer) clearSelection() {
	sheet, selection := viewer.sheet(), viewer.selection()

	var filled []workbook.Position
	collect := func(position workbook.Position, cell workbook.Cell) {
		if cell.Display != "" || cell.HasFormula {
			filled = append(filled, position)
		}
	}

	// Whole rows and columns span far more positions than the sheet has cells.
	if selection.CellCount() > len(sheet.Cells) {
		for position, cell := range sheet.Cells {
			if selection.Contains(position) {
				collect(position, cell)
			}
		}
	} else {
		for row := selection.First.Row; row <= selection.Last.Row; row++ {
			for column := selection.First.Column; column <= selection.Last.Column; column++ {
				position := workbook.Position{Row: row, Column: column}
				if cell, exists := sheet.Cells[position]; exists {
					collect(position, cell)
				}
			}
		}
	}

	viewer.applyEdits(filled, func(workbook.Position) string { return "" })
}

// applyEdits edits several cells as one undo step and reports the ones it had to skip.
func (viewer *Viewer) applyEdits(positions []workbook.Position, input func(workbook.Position) string) {
	var changes []workbook.Change
	skipped := 0

	for _, position := range positions {
		change, err := viewer.book.Edit(viewer.sheetIndex, position, input(position))
		if err != nil {
			skipped++

			continue
		}
		changes = append(changes, change)
	}

	viewer.record(changes)
	if skipped > 0 {
		viewer.setStatus(fmt.Sprintf("%d formula cells were left as they are", skipped), true)
	}
}

// paste types pasted text into the editor, or, outside it, fills cells from the
// active cell: tabs separate columns and line breaks separate rows.
func (viewer *Viewer) paste(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return
	}

	if viewer.editor.active {
		viewer.insertText(text)

		return
	}

	view, sheet := viewer.view(), viewer.sheet()
	values := make(map[workbook.Position]string)
	var positions []workbook.Position
	truncated := false

	for rowOffset, line := range strings.Split(text, "\n") {
		for columnOffset, value := range strings.Split(line, "\t") {
			position := workbook.Position{Row: view.active.Row + rowOffset, Column: view.active.Column + columnOffset}
			if position.Row >= workbook.MaximumRows || position.Column >= workbook.MaximumColumns || len(positions) >= maximumPasteCells {
				truncated = true

				continue
			}
			// Inside a merged area only the top-left cell holds a value.
			if merge, merged := sheet.MergeAt(position); merged && merge.First != position {
				continue
			}
			positions = append(positions, position)
			values[position] = value
		}
	}

	viewer.applyEdits(positions, func(position workbook.Position) string { return values[position] })
	if len(positions) > 0 {
		view.extent = positions[len(positions)-1]
	}
	if truncated {
		viewer.setStatus("The pasted text was larger than the sheet can take; the rest was dropped", true)
	}
}

func (viewer *Viewer) undo() {
	if len(viewer.undoSteps) == 0 {
		viewer.setStatus("Nothing to undo", false)

		return
	}

	action := viewer.undoSteps[len(viewer.undoSteps)-1]
	viewer.undoSteps = viewer.undoSteps[:len(viewer.undoSteps)-1]
	viewer.restore(&action, false)
	viewer.redoSteps = append(viewer.redoSteps, action)
}

func (viewer *Viewer) redo() {
	if len(viewer.redoSteps) == 0 {
		viewer.setStatus("Nothing to redo", false)

		return
	}

	action := viewer.redoSteps[len(viewer.redoSteps)-1]
	viewer.redoSteps = viewer.redoSteps[:len(viewer.redoSteps)-1]
	viewer.restore(&action, true)
	viewer.undoSteps = append(viewer.undoSteps, action)
}

// restore applies one side of a step and shows where it happened.
func (viewer *Viewer) restore(action *step, after bool) {
	viewer.cancelEdit()

	switch {
	case action.structure != nil:
		viewer.restoreStructure(action, after)
	case action.sheet != nil:
		viewer.restoreSheet(action, after)
	default:
		for _, change := range action.changes {
			viewer.book.Restore(change, after)
		}

		viewer.sheetIndex = action.changes[0].SheetIndex
		viewer.afterChange()
		viewer.selectCell(action.changes[0].Position)
	}
}

func (viewer *Viewer) selectCell(position workbook.Position) {
	view := viewer.view()
	position.Row = min(max(position.Row, 0), view.rowCount-1)
	position.Column = min(max(position.Column, 0), view.columnCount-1)

	view.active = viewer.anchorOf(position)
	view.extent = view.active
	viewer.reveal(view.active)
}

func (viewer *Viewer) save() {
	viewer.commitEdit()
	if !viewer.book.Dirty() {
		viewer.setStatus("Nothing to save", false)

		return
	}

	if err := viewer.book.Save(); err != nil {
		viewer.logger.Error("save failed", "error", errorKind(err))
		viewer.setStatus("Not saved: "+err.Error(), true)

		return
	}

	// The workbook is now the file as saved, which earlier steps no longer fit.
	viewer.undoSteps, viewer.redoSteps = nil, nil
	viewer.afterChange()
	viewer.logger.Info("workbook saved")
	viewer.setStatus("Saved", false)
}

// errorKind names a save failure without the file path that its message carries.
func errorKind(err error) string {
	for kind, name := range map[error]string{
		workbook.ErrChangedOnDisk:  "changed on disk",
		workbook.ErrNoSourceFile:   "no source file",
		workbook.ErrSaveUnverified: "verification failed",
	} {
		if errors.Is(err, kind) {
			return name
		}
	}

	return "write failed"
}

func sentence(err error) string {
	message := err.Error()

	return strings.ToUpper(message[:1]) + message[1:]
}
