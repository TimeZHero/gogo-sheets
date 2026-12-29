package viewer

import "github.com/TimeZHero/gogo-sheets/internal/terminal"

// scrollbar is one bar as it sits on screen: a track of cells along one axis
// and the thumb inside it. Positions are screen cells along that axis.
type scrollbar struct {
	start       int
	length      int
	thumbStart  int
	thumbLength int
	// maximum is the last scroll position the bar can reach.
	maximum int
}

// newScrollbar lays out a bar for a view that shows visible of total rows or
// columns, starting at position.
func newScrollbar(start int, length int, position int, visible int, total int) scrollbar {
	bar := scrollbar{start: start, length: length, thumbStart: start, thumbLength: length, maximum: max(total-visible, 0)}
	if length <= 0 || bar.maximum == 0 {
		return bar
	}

	bar.thumbLength = min(max(length*visible/total, 1), length)
	bar.thumbStart = start + (length-bar.thumbLength)*min(position, bar.maximum)/bar.maximum

	return bar
}

func (bar scrollbar) contains(cell int) bool {
	return cell >= bar.start && cell < bar.start+bar.length
}

func (bar scrollbar) onThumb(cell int) bool {
	return cell >= bar.thumbStart && cell < bar.thumbStart+bar.thumbLength
}

// positionFor is the scroll position that puts the thumb's first cell at thumbStart.
func (bar scrollbar) positionFor(thumbStart int) int {
	travel := bar.length - bar.thumbLength
	if travel <= 0 {
		return 0
	}
	offset := min(max(thumbStart-bar.start, 0), travel)

	return (offset*bar.maximum + travel/2) / travel
}

func (viewer *Viewer) rowScrollbar() scrollbar {
	view := viewer.view()

	return newScrollbar(gridTop, viewer.gridHeight(), view.topRow, viewer.gridHeight(), view.rowCount)
}

func (viewer *Viewer) columnScrollbar() scrollbar {
	view := viewer.view()

	return newScrollbar(0, viewer.gridWidth(), view.leftColumn, max(len(viewer.spans), 1), view.columnCount)
}

// scrollbarAt finds the bar under the pointer and the pointer's cell along it.
func (viewer *Viewer) scrollbarAt(event terminal.Event) (mode dragMode, cell int, found bool) {
	switch {
	case event.Column == viewer.gridWidth() && viewer.rowScrollbar().contains(event.Row):
		return dragScrollRows, event.Row, true
	case event.Row == viewer.scrollbarRow() && viewer.columnScrollbar().contains(event.Column):
		return dragScrollColumns, event.Column, true
	}

	return dragNone, 0, false
}

func (viewer *Viewer) scrollbarFor(mode dragMode) scrollbar {
	if mode == dragScrollRows {
		return viewer.rowScrollbar()
	}

	return viewer.columnScrollbar()
}

// pressScrollbar takes hold of the thumb under the pointer. A press on the
// track brings the thumb there first, so the drag carries on from that spot.
func (viewer *Viewer) pressScrollbar(event terminal.Event) bool {
	mode, cell, found := viewer.scrollbarAt(event)
	if !found {
		return false
	}

	bar := viewer.scrollbarFor(mode)
	viewer.drag = mode
	if bar.onThumb(cell) {
		viewer.scrollGrab = cell - bar.thumbStart

		return true
	}

	viewer.scrollGrab = bar.thumbLength / 2
	viewer.dragScrollbar(event)

	return true
}

func (viewer *Viewer) dragScrollbar(event terminal.Event) {
	view := viewer.view()
	bar := viewer.scrollbarFor(viewer.drag)

	cell := event.Row
	if viewer.drag == dragScrollColumns {
		cell = event.Column
	}
	thumbStart := min(max(cell-viewer.scrollGrab, bar.start), bar.start+bar.length-bar.thumbLength)
	// One screen cell stands for many rows; a pointer that stays on its cell must not jump the view.
	if thumbStart == bar.thumbStart {
		return
	}

	if viewer.drag == dragScrollRows {
		view.topRow = bar.positionFor(thumbStart)
	} else {
		view.leftColumn = bar.positionFor(thumbStart)
	}
	viewer.layout()
}

func (viewer *Viewer) drawScrollbars(frame *terminal.Frame) {
	rows, columns := viewer.rowScrollbar(), viewer.columnScrollbar()
	right, bottom := viewer.gridWidth(), viewer.scrollbarRow()

	frame.Fill(right, headerRow, 1, 1, styleChrome)
	frame.Fill(right, rows.start, 1, rows.length, styleScrollTrack)
	frame.Fill(right, rows.thumbStart, 1, rows.thumbLength, styleScrollThumb)

	frame.Fill(0, bottom, viewer.width, 1, styleScrollTrack)
	frame.Fill(columns.thumbStart, bottom, columns.thumbLength, 1, styleScrollThumb)
}
