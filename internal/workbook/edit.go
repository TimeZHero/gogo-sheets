package workbook

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Past this many changed cells every formula is marked stale instead of being
// checked one by one.
const maximumTrackedChanges = 2000

var ErrFormulaCell = errors.New("formula cells cannot be edited yet")

// Change is one cell before and after an edit; nil means no cell.
type Change struct {
	SheetIndex int
	Position   Position
	Before     *Cell
	After      *Cell
}

type cellLocation struct {
	sheet    *Sheet
	position Position
}

// Edit stores what the person typed into a cell. The cell keeps its number
// format, so 0.5 typed into a percent cell shows as 50%. Call RefreshStale once
// after a batch of edits.
func (book *Workbook) Edit(sheetIndex int, position Position, input string) (Change, error) {
	sheet := book.Sheets[sheetIndex]
	change := Change{SheetIndex: sheetIndex, Position: position}

	formatID := 0
	if existing, exists := sheet.Cells[position]; exists {
		if existing.HasFormula {
			return Change{}, ErrFormulaCell
		}
		formatID = existing.FormatID
		change.Before = &existing
	}

	change.After = book.makeCell(input, formatID)
	sheet.put(position, change.After)

	return change, nil
}

// Restore puts a cell back to one side of a change, for undo and redo.
func (book *Workbook) Restore(change Change, after bool) {
	cell := change.Before
	if after {
		cell = change.After
	}

	book.Sheets[change.SheetIndex].put(change.Position, cell)
}

func (book *Workbook) makeCell(input string, formatID int) *Cell {
	format := book.styles.format(formatID)
	cell := &Cell{FormatID: formatID, Style: format.style}

	input = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}

		return character
	}, strings.ToValidUTF8(input, " "))
	trimmed := strings.TrimSpace(input)

	switch {
	case trimmed == "":
		if formatID == 0 {
			return nil
		}

		return cell
	case strings.HasPrefix(input, "'"):
		// A leading apostrophe forces text, as in every spreadsheet.
		cell.Display = input[1:]
	case strings.EqualFold(trimmed, "TRUE") || strings.EqualFold(trimmed, "FALSE"):
		cell.Kind = KindBoolean
		cell.Display = strings.ToUpper(trimmed)
	default:
		number, isNumber := parseTypedNumber(trimmed)
		if !isNumber || format.number.kind == formatText {
			cell.Display = input
			break
		}
		cell.Number = number
		cell.Raw = formatGeneralNumber(number)
		cell.Display, cell.Kind = format.number.render(number, book.usesDate1904)
	}

	if cell.Raw == "" || cell.Kind == KindDate {
		cell.Raw = cell.Display
	}

	return cell
}

// EditText is what the editor starts from: the stored number for numbers and
// dates, so committing it unchanged keeps the cell as it is.
func (cell Cell) EditText() string {
	if cell.Kind == KindNumber || (cell.Kind == KindDate && cell.Number != 0) {
		return formatGeneralNumber(cell.Number)
	}

	return cell.Display
}

// MaximumRows and MaximumColumns are the size of the largest possible sheet.
const (
	MaximumRows    = maximumRows
	MaximumColumns = maximumColumns
)

// parseTypedNumber accepts plain decimals, exponents and a trailing percent sign.
func parseTypedNumber(text string) (float64, bool) {
	digits, isPercent := strings.CutSuffix(text, "%")
	if digits == "" || strings.Trim(digits, "0123456789+-.eE") != "" {
		return 0, false
	}

	number, err := strconv.ParseFloat(digits, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, false
	}
	if isPercent {
		number /= 100
	}

	return number, true
}

// put stores a cell, or removes it when cell is nil, and keeps the sheet's
// change tracking in step.
func (sheet *Sheet) put(position Position, cell *Cell) {
	if existing, exists := sheet.Cells[position]; exists {
		sheet.count(existing, -1)
	}
	delete(sheet.formulas, position)

	if cell == nil {
		delete(sheet.Cells, position)
		sheet.changed[position] = struct{}{}

		return
	}

	sheet.Cells[position] = *cell
	sheet.count(*cell, 1)
	sheet.RowCount = max(sheet.RowCount, position.Row+1)
	sheet.ColumnCount = max(sheet.ColumnCount, position.Column+1)

	if cell.HasFormula {
		sheet.formulas[position] = dependenciesOfText(cell.Formula)
	}
	if cell.fromFile {
		delete(sheet.changed, position)
	} else {
		sheet.changed[position] = struct{}{}
	}
}

func (sheet *Sheet) count(cell Cell, delta int) {
	switch {
	case cell.fromFile && delta < 0:
		sheet.removed[cell.source] = struct{}{}
	case cell.fromFile:
		delete(sheet.removed, cell.source)
	case cell.Display != "":
		sheet.addedCells += delta
	}
}

// reindex rebuilds what is derived from where the cells are, after they moved.
func (sheet *Sheet) reindex() {
	sheet.formulas = make(map[Position]formulaDependencies)
	sheet.RowCount, sheet.ColumnCount = 0, 0

	for position, cell := range sheet.Cells {
		sheet.RowCount = max(sheet.RowCount, position.Row+1)
		sheet.ColumnCount = max(sheet.ColumnCount, position.Column+1)
		if cell.HasFormula {
			sheet.formulas[position] = dependenciesOfText(cell.Formula)
		}
	}

	sheet.mergeIndexes = make(map[Position]int)
	for mergeIndex, merge := range sheet.Merges {
		for row := merge.First.Row; row <= merge.Last.Row; row++ {
			for column := merge.First.Column; column <= merge.Last.Column; column++ {
				sheet.mergeIndexes[Position{Row: row, Column: column}] = mergeIndex
			}
		}
	}
}

func dependenciesOfText(formula string) formulaDependencies {
	if formula == "" {
		return formulaDependencies{everything: true}
	}

	return parseDependencies(formula)
}

// sameValue compares what two cells hold, ignoring the derived stale flag.
func sameValue(first *Cell, second *Cell) bool {
	firstEmpty := first == nil || (first.Display == "" && !first.HasFormula)
	secondEmpty := second == nil || (second.Display == "" && !second.HasFormula)
	if firstEmpty || secondEmpty {
		return firstEmpty == secondEmpty
	}
	if first.HasFormula || second.HasFormula {
		return first.HasFormula == second.HasFormula && first.Formula == second.Formula
	}

	return first.Kind == second.Kind && first.Display == second.Display && first.Raw == second.Raw
}

func (sheet *Sheet) current(position Position) *Cell {
	if cell, exists := sheet.Cells[position]; exists {
		return &cell
	}

	return nil
}

func (sheet *Sheet) dirty() bool {
	return sheet.partName == "" || sheet.Name != sheet.fileName || len(sheet.operations) > 0 ||
		len(sheet.removed) > 0 || sheet.addedCells > 0
}

// Dirty reports whether anything differs from the file.
func (book *Workbook) Dirty() bool {
	if book.structured {
		return true
	}
	for _, sheet := range book.allSheets() {
		if sheet.dirty() {
			return true
		}
	}

	return false
}

// RefreshStale marks every formula whose result may be outdated: those the
// file holds without a result, those whose references broke, those that read
// an edited cell, and those that read another stale formula.
func (book *Workbook) RefreshStale() {
	var frontier []cellLocation
	sheets := book.allSheets()
	edited := book.Dirty()

	for _, sheet := range sheets {
		for position := range sheet.changed {
			frontier = append(frontier, cellLocation{sheet: sheet, position: position})
		}
		for position := range sheet.formulas {
			cell := sheet.Cells[position]
			cell.Stale = cell.Uncalculated || cell.outdated
			sheet.Cells[position] = cell
			if cell.Stale {
				frontier = append(frontier, cellLocation{sheet: sheet, position: position})
			}
		}
	}

	markAll := len(frontier) > maximumTrackedChanges

	for len(frontier) > 0 {
		var reached []cellLocation
		for _, sheet := range sheets {
			for position, dependencies := range sheet.formulas {
				cell := sheet.Cells[position]
				if cell.Stale {
					continue
				}
				if !markAll && !(dependencies.everything && edited) && !book.reads(sheet, dependencies, frontier) {
					continue
				}

				cell.Stale = true
				sheet.Cells[position] = cell
				reached = append(reached, cellLocation{sheet: sheet, position: position})
			}
		}
		frontier = reached
	}
}

func (book *Workbook) reads(sheet *Sheet, dependencies formulaDependencies, locations []cellLocation) bool {
	for _, reference := range dependencies.references {
		target := sheet
		if reference.sheetName != "" {
			target = book.sheetNamed(reference.sheetName)
		}

		cellRange := reference.cellRange()
		for _, location := range locations {
			if location.sheet == target && cellRange.Contains(location.position) {
				return true
			}
		}
	}

	return false
}

func (book *Workbook) sheetNamed(name string) *Sheet {
	for _, sheet := range book.allSheets() {
		if strings.EqualFold(sheet.Name, name) {
			return sheet
		}
	}

	return nil
}
