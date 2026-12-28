// Package workbook reads .xlsx files into plain values ready to display.
package workbook

type Position struct {
	Row    int
	Column int
}

type Range struct {
	First Position
	Last  Position
}

func NewRange(corner Position, opposite Position) Range {
	return Range{
		First: Position{Row: min(corner.Row, opposite.Row), Column: min(corner.Column, opposite.Column)},
		Last:  Position{Row: max(corner.Row, opposite.Row), Column: max(corner.Column, opposite.Column)},
	}
}

func (cellRange Range) Contains(position Position) bool {
	return position.Row >= cellRange.First.Row && position.Row <= cellRange.Last.Row &&
		position.Column >= cellRange.First.Column && position.Column <= cellRange.Last.Column
}

func (cellRange Range) CellCount() int {
	return (cellRange.Last.Row - cellRange.First.Row + 1) * (cellRange.Last.Column - cellRange.First.Column + 1)
}

type Kind int

const (
	KindText Kind = iota
	KindNumber
	KindDate
	KindBoolean
	KindError
)

type Alignment int

const (
	AlignDefault Alignment = iota
	AlignLeft
	AlignCenter
	AlignRight
)

type Color struct {
	Red   uint8
	Green uint8
	Blue  uint8
}

type Style struct {
	Bold          bool
	Italic        bool
	Underline     bool
	Strikethrough bool
	TextColor     *Color
	FillColor     *Color
	Alignment     Alignment
}

type Cell struct {
	// Display is the value as the spreadsheet formats it; Raw is the stored value.
	Display  string
	Raw      string
	Number   float64
	Kind     Kind
	Style    *Style
	FormatID int

	HasFormula bool
	// Formula is the text without the leading "="; empty for a cell that shares
	// the formula of another cell.
	Formula string
	// Uncalculated: the file holds the formula but no result.
	Uncalculated bool
	// Stale: the result may be outdated, because it is uncalculated or reads an edited cell.
	Stale bool

	// fromFile: the cell is the one the file holds at source, content untouched.
	// A save copies such a cell as it is, wherever it has moved to.
	fromFile bool
	source   Position
	// sharedFormula: the file stores the formula once for a group of cells.
	sharedFormula bool
	// formulaChanged: the formula text differs from the file's.
	formulaChanged bool
	// outdated: a cell the formula read was deleted, so its result is wrong.
	outdated bool
}

type Sheet struct {
	Name         string
	Cells        map[Position]Cell
	ColumnWidths map[int]int
	Merges       []Range
	RowCount     int
	ColumnCount  int

	mergeIndexes map[Position]int
	// partName is empty for a sheet that is not in the file yet.
	partName       string
	relationshipID string
	fileName       string
	formulas       map[Position]formulaDependencies
	// changed holds the positions whose content differs from the file.
	changed map[Position]struct{}
	// removed holds where in the file the cells sat that an edit replaced or
	// blanked. Cells that left with a deleted row or column are not in it.
	removed map[Position]struct{}
	// addedCells is how many filled cells are not from the file.
	addedCells int
	// hasParts: other parts of the file (charts, comments, tables) hang off this sheet.
	hasParts bool
	// operations are the rows and columns inserted and deleted since the last save.
	operations []structureOperation
	// blockers are the features of this sheet that inserting or deleting rows
	// and columns would leave pointing at the wrong cells.
	blockers []string
}

func (sheet *Sheet) MergeAt(position Position) (Range, bool) {
	mergeIndex, merged := sheet.mergeIndexes[position]
	if !merged {
		return Range{}, false
	}

	return sheet.Merges[mergeIndex], true
}

type Workbook struct {
	Sheets   []*Sheet
	Warnings []string

	styles       styleSheet
	usesDate1904 bool
	source       sourceFile
	// hidden sheets are not shown, but their formulas follow every change.
	hidden []*Sheet
	// structured: sheets, rows or columns were added, removed or renamed since the last save.
	structured bool
	// blockers are the workbook features that structural changes would break.
	blockers []string
	// deleted are the sheets of the file that were removed since the last save.
	deleted []*Sheet
	// truncated: the file holds more cells than were loaded.
	truncated bool
}

func (book *Workbook) allSheets() []*Sheet {
	return append(append([]*Sheet(nil), book.Sheets...), book.hidden...)
}

func (book *Workbook) CellCount() int {
	total := 0
	for _, sheet := range book.Sheets {
		total += len(sheet.Cells)
	}

	return total
}
