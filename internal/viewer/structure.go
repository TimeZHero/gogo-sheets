package viewer

import (
	"fmt"
	"slices"

	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

// step is one action that can be undone: edited cells, rows or columns
// inserted or deleted, or a sheet added, deleted or renamed.
type step struct {
	changes   []workbook.Change
	structure *workbook.StructureChange
	sheet     *workbook.SheetChange
	// view is what the person saw of a sheet that is gone, for when it comes back.
	view sheetView
}

var structureNames = map[workbook.StructureKind]string{
	workbook.InsertRows:    "insert rows",
	workbook.DeleteRows:    "delete rows",
	workbook.InsertColumns: "insert columns",
	workbook.DeleteColumns: "delete columns",
}

func onColumns(kind workbook.StructureKind) bool {
	return kind == workbook.InsertColumns || kind == workbook.DeleteColumns
}

func inserts(kind workbook.StructureKind) bool {
	return kind == workbook.InsertRows || kind == workbook.InsertColumns
}

// restructure inserts or deletes rows or columns of the current sheet.
func (viewer *Viewer) restructure(kind workbook.StructureKind, index int, count int) {
	viewer.commitEdit()

	change, err := viewer.book.Restructure(viewer.sheetIndex, kind, index, count)
	if err != nil {
		viewer.logger.Info("structure change refused", "kind", structureNames[kind])
		viewer.setStatus(sentence(err), true)

		return
	}

	viewer.logger.Info("structure changed", "kind", structureNames[kind], "count", count)
	viewer.shiftWidths(kind, index, count)
	viewer.push(step{structure: &change})
	viewer.selectStructure(change)
}

// selectStructure puts the active cell on the first row or column a change touched.
func (viewer *Viewer) selectStructure(change workbook.StructureChange) {
	position := viewer.view().active
	if onColumns(change.Kind) {
		position.Column = change.Index
	} else {
		position.Row = change.Index
	}
	viewer.selectCell(position)
}

// shiftWidths moves the widths the person dragged along with their columns.
func (viewer *Viewer) shiftWidths(kind workbook.StructureKind, index int, count int) {
	if !onColumns(kind) {
		return
	}

	view := viewer.view()
	widths := make(map[int]int, len(view.widths))
	for column, width := range view.widths {
		switch {
		case column < index:
			widths[column] = width
		case inserts(kind):
			widths[column+count] = width
		case column >= index+count:
			widths[column-count] = width
		}
	}
	view.widths = widths
}

func (viewer *Viewer) restoreStructure(action *step, after bool) {
	change := *action.structure
	viewer.sheetIndex = change.SheetIndex
	kind := change.Kind

	if after {
		redone, err := viewer.book.Restructure(change.SheetIndex, change.Kind, change.Index, change.Count)
		if err != nil {
			viewer.setStatus(sentence(err), true)

			return
		}
		action.structure = &redone
	} else {
		viewer.book.UndoRestructure(change)
		kind = map[workbook.StructureKind]workbook.StructureKind{
			workbook.InsertRows:    workbook.DeleteRows,
			workbook.DeleteRows:    workbook.InsertRows,
			workbook.InsertColumns: workbook.DeleteColumns,
			workbook.DeleteColumns: workbook.InsertColumns,
		}[kind]
	}

	viewer.shiftWidths(kind, change.Index, change.Count)
	viewer.afterChange()
	viewer.selectStructure(change)
}

func (viewer *Viewer) insertView(sheetIndex int, view sheetView) {
	viewer.views = slices.Insert(viewer.views, sheetIndex, view)
	viewer.sheetIndex = sheetIndex
}

func (viewer *Viewer) removeView(sheetIndex int) sheetView {
	removed := viewer.views[sheetIndex]
	viewer.views = slices.Delete(viewer.views, sheetIndex, sheetIndex+1)
	if sheetIndex < viewer.sheetIndex || viewer.sheetIndex >= len(viewer.views) {
		viewer.sheetIndex--
	}

	return removed
}

func (viewer *Viewer) addSheet() {
	viewer.commitEdit()

	change := viewer.book.AddSheet()
	viewer.insertView(change.Index, newSheetView(viewer.book.Sheets[change.Index]))
	viewer.drag = dragNone
	viewer.logger.Info("sheet added", "sheets", len(viewer.book.Sheets))
	viewer.push(step{sheet: &change})
}

func (viewer *Viewer) deleteSheet() {
	viewer.commitEdit()

	change, err := viewer.book.DeleteSheet(viewer.sheetIndex)
	if err != nil {
		viewer.logger.Info("sheet deletion refused")
		viewer.setStatus(sentence(err), true)

		return
	}

	removed := viewer.removeView(change.Index)
	viewer.drag = dragNone
	viewer.logger.Info("sheet deleted", "sheets", len(viewer.book.Sheets))
	viewer.push(step{sheet: &change, view: removed})
}

func (viewer *Viewer) renameSheet(name string) {
	change, err := viewer.book.RenameSheet(viewer.sheetIndex, name)
	if err != nil {
		viewer.logger.Info("sheet rename refused")
		viewer.setStatus(sentence(err), true)

		return
	}

	viewer.logger.Info("sheet renamed", "sheet", viewer.sheetIndex+1)
	viewer.push(step{sheet: &change})
}

func (viewer *Viewer) restoreSheet(action *step, after bool) {
	change := *action.sheet
	viewer.book.RestoreSheetChange(change, after)
	viewer.drag = dragNone

	switch {
	case change.Kind == workbook.SheetRenamed:
		viewer.sheetIndex = change.Index
	case (change.Kind == workbook.SheetAdded) == after:
		view := action.view
		if view.widths == nil {
			view = newSheetView(viewer.book.Sheets[change.Index])
		}
		viewer.insertView(change.Index, view)
	default:
		action.view = viewer.removeView(change.Index)
	}

	viewer.afterChange()
}

func countOf(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", count, noun)
}

func spanOf(noun string, first string, last string) string {
	if first == last {
		return noun + " " + first
	}

	return noun + "s " + first + "-" + last
}

// cellMenuItems offers row actions unless whole columns are selected, and
// column actions unless whole rows are.
func (viewer *Viewer) cellMenuItems() []menuItem {
	view, selection := viewer.view(), viewer.selection()
	rows := selection.Last.Row - selection.First.Row + 1
	columns := selection.Last.Column - selection.First.Column + 1
	var items []menuItem

	if rows < view.rowCount {
		items = append(items,
			menuItem{label: "Insert " + countOf(rows, "row") + " above", run: func() { viewer.restructure(workbook.InsertRows, selection.First.Row, rows) }},
			menuItem{label: "Insert " + countOf(rows, "row") + " below", run: func() { viewer.restructure(workbook.InsertRows, selection.Last.Row+1, rows) }},
			menuItem{
				label: "Delete " + spanOf("row", itoa(selection.First.Row+1), itoa(selection.Last.Row+1)),
				run:   func() { viewer.restructure(workbook.DeleteRows, selection.First.Row, rows) },
			},
		)
	}
	if columns < view.columnCount {
		items = append(items,
			menuItem{label: "Insert " + countOf(columns, "column") + " left", run: func() { viewer.restructure(workbook.InsertColumns, selection.First.Column, columns) }},
			menuItem{label: "Insert " + countOf(columns, "column") + " right", run: func() { viewer.restructure(workbook.InsertColumns, selection.Last.Column+1, columns) }},
			menuItem{
				label: "Delete " + spanOf("column", workbook.ColumnName(selection.First.Column), workbook.ColumnName(selection.Last.Column)),
				run:   func() { viewer.restructure(workbook.DeleteColumns, selection.First.Column, columns) },
			},
		)
	}

	return items
}

func (viewer *Viewer) sheetMenuItems() []menuItem {
	return []menuItem{
		{label: "Rename sheet", run: viewer.startRenaming},
		{label: "Delete sheet", run: viewer.deleteSheet},
		{label: "New sheet", run: viewer.addSheet},
	}
}
