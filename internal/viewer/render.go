package viewer

import (
	"strconv"
	"strings"

	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

func itoa(value int) string {
	return strconv.Itoa(value)
}

// Render draws the whole screen: title, formula bar, column headers, grid and sheet tabs.
func (viewer *Viewer) Render() *terminal.Frame {
	frame := terminal.NewFrame(viewer.width, viewer.height, styleSheet)
	if viewer.tooSmall() {
		frame.Write(0, 0, viewer.width, "Window too small", styleSheet)

		return frame
	}

	viewer.layout()
	viewer.drawTitle(frame)
	viewer.drawFormulaBar(frame)
	viewer.drawColumnHeaders(frame)
	for line := range viewer.gridHeight() {
		viewer.drawGridRow(frame, line)
	}
	viewer.drawScrollbars(frame)
	viewer.drawTabs(frame)
	viewer.drawMenu(frame)

	return frame
}

func (viewer *Viewer) drawTitle(frame *terminal.Frame) {
	frame.Fill(0, titleRow, viewer.width, 1, styleChrome)

	notice, noticeStyle := keysHint, styleChrome
	if viewer.status != "" {
		notice, noticeStyle = viewer.status+" ", styleStatus
		if viewer.statusIsError {
			noticeStyle = styleStatusError
		}
	}
	noticeWidth := min(terminal.TextWidth(notice), viewer.width/2+viewer.width/4)

	name := viewer.fileName
	if viewer.book.Dirty() {
		name += unsavedMarker
	}
	used := frame.Write(1, titleRow, viewer.width, "▦ ", styleBrand)
	frame.Write(1+used, titleRow, viewer.width-used-noticeWidth-2, name, styleTitle)
	frame.Write(viewer.width-noticeWidth, titleRow, noticeWidth, notice, noticeStyle)
}

func (viewer *Viewer) selectionName() string {
	selection := viewer.selection()
	if selection.First == selection.Last {
		return selection.First.Reference()
	}

	return selection.First.Reference() + ":" + selection.Last.Reference()
}

func (viewer *Viewer) drawFormulaBar(frame *terminal.Frame) {
	frame.Fill(0, formulaRow, viewer.width, 1, styleSheet)
	frame.Write(1, formulaRow, nameBoxWidth-1, viewer.selectionName(), styleSheet)
	frame.Write(nameBoxWidth, formulaRow, 1, verticalDivider, styleSheetDivider)
	used := frame.Write(nameBoxWidth+1, formulaRow, viewer.width, formulaLabel, styleFormulaLabel)

	frame.Write(nameBoxWidth+1+used, formulaRow, viewer.width, viewer.formulaBarText(), styleSheet)
}

// formulaBarText is what is being typed, or else the formula or stored value of the active cell.
func (viewer *Viewer) formulaBarText() string {
	if viewer.editor.active && !viewer.editor.renaming {
		return string(viewer.editor.buffer)
	}

	cell, filled := viewer.sheet().Cells[viewer.view().active]
	if !filled {
		return ""
	}

	text := cell.Raw
	if cell.HasFormula && cell.Formula != "" {
		text = "=" + cell.Formula
	}
	if cell.Stale {
		text += staleNote
	}

	return text
}

func (viewer *Viewer) drawColumnHeaders(frame *terminal.Frame) {
	selection := viewer.selection()
	frame.Fill(0, headerRow, viewer.width, 1, styleChrome)

	for _, span := range viewer.spans {
		style := styleChrome
		if span.column >= selection.First.Column && span.column <= selection.Last.Column {
			style = styleChromeActive
		}

		name := workbook.ColumnName(span.column)
		frame.Fill(span.left, headerRow, span.width, 1, style)
		frame.Write(span.left+max((span.width-len(name))/2, 0), headerRow, span.width, name, style)
		frame.Write(span.left+span.width, headerRow, 1, verticalDivider, styleChromeDivider)
	}
}

func (viewer *Viewer) drawGridRow(frame *terminal.Frame, line int) {
	view, sheet := viewer.view(), viewer.sheet()
	row, screenRow := view.topRow+line, gridTop+line
	gutter := viewer.gutterWidth()

	if row >= view.rowCount {
		frame.Fill(0, screenRow, viewer.width, 1, styleOutside)

		return
	}

	selection := viewer.selection()
	gutterStyle := styleChrome
	if row >= selection.First.Row && row <= selection.Last.Row {
		gutterStyle = styleChromeActive
	}
	frame.Fill(0, screenRow, gutter, 1, gutterStyle)
	label := itoa(row + 1)
	frame.Write(gutter-1-len(label), screenRow, len(label), label, gutterStyle)

	for _, span := range viewer.spans {
		position := workbook.Position{Row: row, Column: span.column}
		background := viewer.cellBackground(position, selection)
		frame.Fill(span.left, screenRow, span.width+1, 1, terminal.Style{Foreground: colorGridLine, Background: background})

		merge, merged := sheet.MergeAt(position)
		if !merged || span.column == merge.Last.Column {
			frame.WriteOver(span.left+span.width, screenRow, 1, verticalDivider, terminal.Style{Foreground: colorGridLine})
		}
	}

	for spanIndex, span := range viewer.spans {
		position := workbook.Position{Row: row, Column: span.column}
		merge, merged := sheet.MergeAt(position)
		if merged && position != merge.First {
			continue
		}

		cell, filled := sheet.Cells[position]
		if !filled || cell.Display == "" {
			continue
		}

		available := viewer.availableWidth(spanIndex, row, cell, merge, merged)
		viewer.drawCellText(frame, span.left, screenRow, available, cell)
	}

	viewer.drawActiveMarkers(frame, row, screenRow)
	viewer.drawEditor(frame, row, screenRow)
}

// cellBackground starts from the fill of the cell, or of the merged area it
// belongs to, and tints it when the cell is selected.
func (viewer *Viewer) cellBackground(position workbook.Position, selection workbook.Range) terminal.Color {
	sheet := viewer.sheet()
	background := colorSheet

	styled := position
	if merge, merged := sheet.MergeAt(position); merged {
		styled = merge.First
	}
	if cell, filled := sheet.Cells[styled]; filled && cell.Style != nil && cell.Style.FillColor != nil {
		background = toTerminalColor(*cell.Style.FillColor)
	}

	if selection.First != selection.Last && selection.Contains(position) && position != viewer.view().active {
		return blend(background, colorAccent, selectionTint)
	}

	return background
}

// availableWidth is how far a cell's text may run: across its merged area, or,
// for text that does not fit, over the empty cells to its right.
func (viewer *Viewer) availableWidth(spanIndex int, row int, cell workbook.Cell, merge workbook.Range, merged bool) int {
	sheet := viewer.sheet()
	available := viewer.spans[spanIndex].width

	if merged {
		for next := spanIndex + 1; next < len(viewer.spans) && viewer.spans[next].column <= merge.Last.Column; next++ {
			available += 1 + viewer.spans[next].width
		}

		return available
	}

	if alignmentOf(cell) != workbook.AlignLeft {
		return available
	}

	needed := terminal.TextWidth(cell.Display)
	for next := spanIndex + 1; next < len(viewer.spans) && available < needed; next++ {
		neighbour := workbook.Position{Row: row, Column: viewer.spans[next].column}
		if occupant, occupied := sheet.Cells[neighbour]; occupied && occupant.Display != "" {
			break
		}
		if _, neighbourMerged := sheet.MergeAt(neighbour); neighbourMerged {
			break
		}
		available += 1 + viewer.spans[next].width
	}

	return available
}

func alignmentOf(cell workbook.Cell) workbook.Alignment {
	if cell.Style != nil && cell.Style.Alignment != workbook.AlignDefault {
		return cell.Style.Alignment
	}

	switch cell.Kind {
	case workbook.KindNumber, workbook.KindDate:
		return workbook.AlignRight
	case workbook.KindBoolean, workbook.KindError:
		return workbook.AlignCenter
	default:
		return workbook.AlignLeft
	}
}

func (viewer *Viewer) drawCellText(frame *terminal.Frame, left int, screenRow int, available int, cell workbook.Cell) {
	text := cell.Display
	needed := terminal.TextWidth(text)

	// A number that does not fit is replaced, never cut: a truncated number reads as a different value.
	if needed > available && (cell.Kind == workbook.KindNumber || cell.Kind == workbook.KindDate) {
		text = strings.Repeat("#", available)
		needed = available
	}

	offset := 0
	switch alignmentOf(cell) {
	case workbook.AlignRight:
		offset = max(available-needed, 0)
	case workbook.AlignCenter:
		offset = max((available-needed)/2, 0)
	}

	style := terminal.Style{Foreground: colorText}
	if cell.Style != nil {
		style.Bold = cell.Style.Bold
		style.Italic = cell.Style.Italic
		style.Underline = cell.Style.Underline
		style.Strikethrough = cell.Style.Strikethrough
		if cell.Style.TextColor != nil {
			style.Foreground = toTerminalColor(*cell.Style.TextColor)
		}
	}

	// A stale result is drawn muted and slanted: it is the last known value, not the current one.
	if cell.Stale {
		style = styleStale
	}

	frame.WriteOver(left+offset, screenRow, available-offset, text, style)
}

// drawEditor shows the text being typed over the active cell, growing to the
// right as far as the text needs, with the cursor as a block.
func (viewer *Viewer) drawEditor(frame *terminal.Frame, row int, screenRow int) {
	if !viewer.editor.active || viewer.editor.renaming || viewer.view().active.Row != row {
		return
	}

	for _, span := range viewer.spans {
		if span.column != viewer.view().active.Column {
			continue
		}

		buffer, cursor := viewer.editor.buffer, viewer.editor.cursor
		width := min(max(span.width, terminal.TextWidth(string(buffer))+1), viewer.gridWidth()-span.left)

		// Scroll the text so the cursor stays inside the editor.
		first := 0
		for terminal.TextWidth(string(buffer[first:cursor])) >= width {
			first++
		}

		frame.Fill(span.left, screenRow, width, 1, styleEditor)
		frame.Write(span.left, screenRow, width, string(buffer[first:]), styleEditor)

		underCursor := " "
		if cursor < len(buffer) {
			underCursor = string(buffer[cursor])
		}
		frame.Write(span.left+terminal.TextWidth(string(buffer[first:cursor])), screenRow, width, underCursor, styleEditorCursor)
	}
}

// drawActiveMarkers frames the active cell, or the merged area it anchors, with
// a bar on each side: the closest a character grid gets to a border.
func (viewer *Viewer) drawActiveMarkers(frame *terminal.Frame, row int, screenRow int) {
	active := viewer.view().active
	if active.Row != row {
		return
	}

	lastColumn := active.Column
	if merge, merged := viewer.sheet().MergeAt(active); merged {
		lastColumn = merge.Last.Column
	}

	for _, span := range viewer.spans {
		if span.column == active.Column {
			frame.WriteOver(span.left-1, screenRow, 1, activeLeftMarker, styleActiveMarker)
		}
		if span.column == lastColumn {
			frame.WriteOver(span.left+span.width, screenRow, 1, activeRightMarker, styleActiveMarker)
		}
	}
}

func (viewer *Viewer) drawTabs(frame *terminal.Frame) {
	row := viewer.tabsRow()
	frame.Fill(0, row, viewer.width, 1, styleChrome)

	summary := viewer.selectionSummary()
	summaryWidth := terminal.TextWidth(summary)
	tabsLimit := viewer.width
	if summary != "" && summaryWidth+2 < viewer.width/2 {
		frame.Write(viewer.width-summaryWidth-1, row, summaryWidth, summary, styleChrome)
		tabsLimit = viewer.width - summaryWidth - 2
	}

	viewer.tabs = viewer.tabs[:0]
	left := 1
	for sheetIndex := viewer.firstVisibleTab(tabsLimit); sheetIndex < len(viewer.book.Sheets) && left < tabsLimit; sheetIndex++ {
		label := " " + viewer.book.Sheets[sheetIndex].Name + " "
		style := styleChrome
		if sheetIndex == viewer.sheetIndex {
			style = styleActiveTab
		}

		width := 0
		if sheetIndex == viewer.sheetIndex && viewer.editor.renaming {
			width = viewer.drawTabEditor(frame, left, row, tabsLimit-left)
		} else {
			width = frame.Write(left, row, tabsLimit-left, label, style)
		}
		viewer.tabs = append(viewer.tabs, tabSpan{sheetIndex: sheetIndex, left: left, width: width})
		left += width + 1
	}

	if left < tabsLimit {
		width := frame.Write(left, row, tabsLimit-left, newSheetLabel, styleChrome)
		viewer.tabs = append(viewer.tabs, tabSpan{sheetIndex: newSheetTab, left: left, width: width})
	}
}

// drawTabEditor shows the sheet name being typed in place of its tab.
func (viewer *Viewer) drawTabEditor(frame *terminal.Frame, left int, row int, available int) int {
	buffer, cursor := viewer.editor.buffer, viewer.editor.cursor
	width := min(terminal.TextWidth(string(buffer))+3, available)

	frame.Fill(left, row, width, 1, styleEditor)
	frame.Write(left+1, row, width-1, string(buffer), styleEditor)

	underCursor := " "
	if cursor < len(buffer) {
		underCursor = string(buffer[cursor])
	}
	cursorOffset := 1 + terminal.TextWidth(string(buffer[:cursor]))
	frame.Write(left+cursorOffset, row, max(width-cursorOffset, 0), underCursor, styleEditorCursor)

	return width
}

// firstVisibleTab skips leading tabs until the active one fits on the row.
func (viewer *Viewer) firstVisibleTab(tabsLimit int) int {
	tabWidth := func(sheetIndex int) int {
		return terminal.TextWidth(viewer.book.Sheets[sheetIndex].Name) + 3
	}

	first, used := viewer.sheetIndex, tabWidth(viewer.sheetIndex)
	for first > 0 && used+tabWidth(first-1) < tabsLimit {
		first--
		used += tabWidth(first)
	}

	return first
}

// selectionSummary is the sum, average and count of a multi-cell selection.
func (viewer *Viewer) selectionSummary() string {
	view, sheet := viewer.view(), viewer.sheet()
	selection := viewer.selection()
	if selection.First == selection.Last {
		return ""
	}
	if view.summarised && view.summaryRange == selection {
		return view.summary
	}

	sum, numbers, filled := 0.0, 0, 0
	count := func(cell workbook.Cell) {
		if cell.Display == "" {
			return
		}
		filled++
		if cell.Kind == workbook.KindNumber {
			sum += cell.Number
			numbers++
		}
	}

	// Whole rows and columns span far more positions than the sheet has cells.
	if selection.CellCount() > len(sheet.Cells) {
		for position, cell := range sheet.Cells {
			if selection.Contains(position) {
				count(cell)
			}
		}
	} else {
		for row := selection.First.Row; row <= selection.Last.Row; row++ {
			for column := selection.First.Column; column <= selection.Last.Column; column++ {
				if cell, exists := sheet.Cells[workbook.Position{Row: row, Column: column}]; exists {
					count(cell)
				}
			}
		}
	}

	summary := ""
	switch {
	case numbers > 1:
		summary = "Sum: " + formatSummary(sum) + "  Avg: " + formatSummary(sum/float64(numbers)) + "  Count: " + itoa(filled)
	case filled > 1:
		summary = "Count: " + itoa(filled)
	}
	view.summary, view.summaryRange, view.summarised = summary, selection, true

	return summary
}

func formatSummary(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
