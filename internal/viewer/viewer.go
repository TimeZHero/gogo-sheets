// Package viewer shows a workbook as a spreadsheet grid and reacts to keys and the mouse.
package viewer

import (
	"context"
	"log/slog"
	"time"

	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

const (
	titleRow   = 0
	formulaRow = 1
	headerRow  = 2
	gridTop    = 3
	chromeRows = 5

	minimumWidth  = 30
	minimumHeight = 8

	defaultColumnWidth = 12
	minimumColumnWidth = 2
	maximumColumnWidth = 80
	minimumGutterWidth = 4

	// A sheet always offers at least this much empty grid, like a blank spreadsheet.
	minimumRows       = 1000
	minimumColumns    = 26
	spareRows         = 100
	spareColumns      = 10
	wheelRows         = 3
	wheelColumns      = 1
	nameBoxWidth      = 12
	formulaLabel      = " fx "
	staleNote         = "   (outdated until a spreadsheet app recalculates it)"
	keysHint          = "Ctrl+O menu · Ctrl+S save · Ctrl+Q quit "
	newSheetLabel     = " + "
	newSheetTab       = -1
	unsavedMarker     = " •"
	maximumPasteCells = 50_000

	doubleClickInterval = 400 * time.Millisecond
	verticalDivider     = "│"
	activeLeftMarker    = "▐"
	activeRightMarker   = "▌"
)

type dragMode int

const (
	dragNone dragMode = iota
	dragCells
	dragRows
	dragColumns
	dragResize
	dragScrollRows
	dragScrollColumns
)

// sheetView is what the person sees of one sheet: scroll position, selection
// and the column widths they changed.
type sheetView struct {
	topRow       int
	leftColumn   int
	active       workbook.Position
	extent       workbook.Position
	widths       map[int]int
	rowCount     int
	columnCount  int
	summary      string
	summaryRange workbook.Range
	summarised   bool
}

type columnSpan struct {
	column int
	left   int
	width  int
}

type tabSpan struct {
	sheetIndex int
	left       int
	width      int
}

type Viewer struct {
	book       *workbook.Workbook
	fileName   string
	logger     *slog.Logger
	views      []sheetView
	sheetIndex int
	width      int
	height     int

	spans        []columnSpan
	tabs         []tabSpan
	drag         dragMode
	resizeColumn int
	resizeLeft   int
	// scrollGrab is how far into the thumb the pointer took hold of a scrollbar.
	scrollGrab int

	editor        editor
	menu          menu
	undoSteps     []step
	redoSteps     []step
	status        string
	statusIsError bool
	// quitArmed: the person was told about unsaved changes and may quit by asking again.
	quitArmed bool
	lastClick click
	now       func() time.Time
}

// editor is the text being typed into the active cell, or, when renaming,
// the new name of the current sheet.
type editor struct {
	active   bool
	renaming bool
	initial  string
	buffer   []rune
	cursor   int
}

type click struct {
	sheetIndex int
	position   workbook.Position
	at         time.Time
}

func New(book *workbook.Workbook, fileName string, logger *slog.Logger) *Viewer {
	viewer := &Viewer{book: book, fileName: fileName, logger: logger, views: make([]sheetView, len(book.Sheets)), now: time.Now}
	for sheetIndex, sheet := range book.Sheets {
		viewer.views[sheetIndex] = newSheetView(sheet)
	}

	return viewer
}

func newSheetView(sheet *workbook.Sheet) sheetView {
	return sheetView{
		widths:      make(map[int]int),
		rowCount:    max(sheet.RowCount+spareRows, minimumRows),
		columnCount: max(sheet.ColumnCount+spareColumns, minimumColumns),
	}
}

func (viewer *Viewer) sheet() *workbook.Sheet {
	return viewer.book.Sheets[viewer.sheetIndex]
}

func (viewer *Viewer) view() *sheetView {
	return &viewer.views[viewer.sheetIndex]
}

func (viewer *Viewer) Resize(width int, height int) {
	viewer.width, viewer.height = width, height
	viewer.layout()
}

func (viewer *Viewer) gridHeight() int {
	return max(viewer.height-chromeRows, 0)
}

// gridWidth leaves the last screen column to the vertical scrollbar.
func (viewer *Viewer) gridWidth() int {
	return max(viewer.width-1, 0)
}

func (viewer *Viewer) scrollbarRow() int {
	return viewer.height - 2
}

func (viewer *Viewer) tabsRow() int {
	return viewer.height - 1
}

func (viewer *Viewer) tooSmall() bool {
	return viewer.width < minimumWidth || viewer.height < minimumHeight
}

func (viewer *Viewer) selection() workbook.Range {
	view := viewer.view()

	return workbook.NewRange(view.active, view.extent)
}

func (viewer *Viewer) columnWidth(column int) int {
	if width, resized := viewer.view().widths[column]; resized {
		return width
	}
	if width, defined := viewer.sheet().ColumnWidths[column]; defined {
		return min(max(width, minimumColumnWidth), maximumColumnWidth)
	}

	return defaultColumnWidth
}

func (viewer *Viewer) gutterWidth() int {
	lastVisibleRow := viewer.view().topRow + viewer.gridHeight()

	return max(len(itoa(lastVisibleRow))+2, minimumGutterWidth)
}

// layout works out which columns are on screen; hit-testing relies on it.
func (viewer *Viewer) layout() {
	view := viewer.view()
	viewer.spans = viewer.spans[:0]

	left := viewer.gutterWidth()
	for column := view.leftColumn; column < view.columnCount && left < viewer.gridWidth(); column++ {
		width := viewer.columnWidth(column)
		viewer.spans = append(viewer.spans, columnSpan{column: column, left: left, width: min(width, viewer.gridWidth()-left)})
		left += width + 1
	}
}

// Run draws the viewer and handles input until the person quits or ctx ends.
func (viewer *Viewer) Run(ctx context.Context, session *terminal.Session) error {
	for {
		width, height, err := session.Size()
		if err != nil {
			return err
		}
		viewer.Resize(width, height)
		if err := session.Draw(viewer.Render()); err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			viewer.logger.Info("viewer stopped", "reason", "signal")

			return nil
		case <-session.Resized():
		case event, open := <-session.Events():
			if !open {
				viewer.logger.Info("viewer stopped", "reason", "input closed")

				return nil
			}
			if viewer.handleBurst(event, session.Events()) {
				viewer.logger.Info("viewer stopped", "reason", "quit")

				return nil
			}
		}
	}
}

// handleBurst handles an event and whatever is already queued behind it, so a
// fast drag or scroll is drawn once instead of once per event.
func (viewer *Viewer) handleBurst(event terminal.Event, queued <-chan terminal.Event) (quit bool) {
	for {
		if viewer.Handle(event) {
			return true
		}

		select {
		case next, open := <-queued:
			if !open {
				return true
			}
			event = next
		default:
			return false
		}
	}
}
