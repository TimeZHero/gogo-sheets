package workbook

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type StructureKind int

const (
	InsertRows StructureKind = iota + 1
	DeleteRows
	InsertColumns
	DeleteColumns
)

const maximumSheetNameLength = 31

var (
	ErrStructureBlocked = errors.New("not possible")
	ErrSheetFull        = errors.New("the sheet has no room left for that")
	ErrLastSheet        = errors.New("a workbook needs at least one sheet")
	ErrSheetName        = errors.New("a sheet name needs 1 to 31 characters, none of \\ / ? * [ ] : and no apostrophe at either end")
	ErrSheetNameTaken   = errors.New("another sheet already has that name")
	ErrSheetAttachments = errors.New("this sheet has charts, comments, tables or links attached, which gogo-sheets cannot remove yet")
)

// structureOperation inserts or deletes count rows or columns at index.
type structureOperation struct {
	kind  StructureKind
	index int
	count int
}

func (operation structureOperation) onRows() bool {
	return operation.kind == InsertRows || operation.kind == DeleteRows
}

func (operation structureOperation) inserts() bool {
	return operation.kind == InsertRows || operation.kind == InsertColumns
}

func (operation structureOperation) limit() int {
	if operation.onRows() {
		return maximumRows
	}

	return maximumColumns
}

func (operation structureOperation) inverse() structureOperation {
	inverses := map[StructureKind]StructureKind{InsertRows: DeleteRows, DeleteRows: InsertRows, InsertColumns: DeleteColumns, DeleteColumns: InsertColumns}
	operation.kind = inverses[operation.kind]

	return operation
}

// adjust maps the span first..last of row or column numbers through the
// operation. It is not valid when nothing of the span is left.
func (operation structureOperation) adjust(first int, last int) (int, int, bool) {
	if operation.inserts() {
		if first >= operation.index {
			first += operation.count
		}
		if last >= operation.index {
			last += operation.count
		}

		return first, last, last < operation.limit()
	}

	end := operation.index + operation.count
	switch {
	case first >= end:
		first -= operation.count
	case first >= operation.index:
		first = operation.index
	}
	switch {
	case last >= end:
		last -= operation.count
	case last >= operation.index:
		last = operation.index - 1
	}

	return first, last, first <= last
}

func (operation structureOperation) move(coordinate int) (int, bool) {
	moved, _, kept := operation.adjust(coordinate, coordinate)

	return moved, kept
}

func (operation structureOperation) movePosition(position Position) (Position, bool) {
	kept := false
	if operation.onRows() {
		position.Row, kept = operation.move(position.Row)
	} else {
		position.Column, kept = operation.move(position.Column)
	}

	return position, kept
}

func (operation structureOperation) moveRange(cellRange Range) (Range, bool) {
	valid := false
	if operation.onRows() {
		cellRange.First.Row, cellRange.Last.Row, valid = operation.adjust(cellRange.First.Row, cellRange.Last.Row)
	} else {
		cellRange.First.Column, cellRange.Last.Column, valid = operation.adjust(cellRange.First.Column, cellRange.Last.Column)
	}

	return cellRange, valid
}

// formulaEdit is one formula cell before and after its text was rewritten.
type formulaEdit struct {
	sheet    *Sheet
	position Position
	before   Cell
	after    Cell
}

// StructureChange is what inserting or deleting rows or columns did, kept so it can be undone.
type StructureChange struct {
	SheetIndex int
	Kind       StructureKind
	Index      int
	Count      int

	sheet         *Sheet
	removed       map[Position]Cell
	merges        []Range
	columnWidths  map[int]int
	changed       map[Position]struct{}
	formulaEdits  []formulaEdit
	wasStructured bool
}

// WorkbookBlocker names what in the workbook stops sheets from being renamed
// or deleted and rows and columns from moving; empty when nothing does.
// gogo-sheets does not read those features, so it could not keep them pointing at
// the right cells.
func (book *Workbook) WorkbookBlocker() string {
	return strings.Join(book.blockers, ", ")
}

// StructureBlocker is WorkbookBlocker plus what the sheet itself holds.
func (book *Workbook) StructureBlocker(sheetIndex int) string {
	return strings.Join(append(slices.Clone(book.blockers), book.Sheets[sheetIndex].blockers...), ", ")
}

func blocked(reason string) error {
	return fmt.Errorf("%w: this file has %s, which gogo-sheets cannot move", ErrStructureBlocked, reason)
}

// Restructure inserts or deletes count rows or columns at index. Cells, merged
// areas and the references of every formula in the workbook move along.
func (book *Workbook) Restructure(sheetIndex int, kind StructureKind, index int, count int) (StructureChange, error) {
	sheet := book.Sheets[sheetIndex]
	operation := structureOperation{kind: kind, index: index, count: count}

	if reason := book.StructureBlocker(sheetIndex); reason != "" {
		return StructureChange{}, blocked(reason)
	}
	extent := sheet.ColumnCount
	if operation.onRows() {
		extent = sheet.RowCount
	}
	if count < 1 || index < 0 || index+count > operation.limit() || (operation.inserts() && extent+count > operation.limit()) {
		return StructureChange{}, ErrSheetFull
	}

	change := StructureChange{
		SheetIndex: sheetIndex, Kind: kind, Index: index, Count: count,
		sheet:         sheet,
		merges:        slices.Clone(sheet.Merges),
		columnWidths:  maps.Clone(sheet.ColumnWidths),
		changed:       maps.Clone(sheet.changed),
		wasStructured: book.structured,
	}

	change.removed = sheet.shiftCells(operation)
	sheet.shiftLayout(operation)
	sheet.reindex()
	sheet.operations = append(sheet.operations, operation)
	book.structured = true

	change.formulaEdits = book.rewriteFormulas(func(formulaSheet *Sheet, token referenceToken) tokenRewrite {
		return operation.rewriteToken(token, formulaSheet == sheet, sheet.Name)
	})

	return change, nil
}

// UndoRestructure puts back what Restructure changed. Changes are undone in
// reverse order, so the sheet is as Restructure left it.
func (book *Workbook) UndoRestructure(change StructureChange) {
	book.applyFormulaEdits(change.formulaEdits, false)

	sheet := change.sheet
	sheet.shiftCells(structureOperation{kind: change.Kind, index: change.Index, count: change.Count}.inverse())
	for position, cell := range change.removed {
		sheet.Cells[position] = cell
	}
	sheet.Merges = change.merges
	sheet.ColumnWidths = change.columnWidths
	sheet.changed = change.changed
	sheet.reindex()
	sheet.operations = sheet.operations[:len(sheet.operations)-1]
	book.structured = change.wasStructured
}

func (sheet *Sheet) shiftCells(operation structureOperation) (removed map[Position]Cell) {
	moved := make(map[Position]Cell, len(sheet.Cells))
	removed = make(map[Position]Cell)

	for position, cell := range sheet.Cells {
		target, kept := operation.movePosition(position)
		if !kept {
			removed[position] = cell

			continue
		}
		moved[target] = cell
	}
	sheet.Cells = moved

	changed := make(map[Position]struct{}, len(sheet.changed))
	for position := range sheet.changed {
		if target, kept := operation.movePosition(position); kept {
			changed[target] = struct{}{}
		}
	}
	sheet.changed = changed

	return removed
}

// mapSpan follows the span first..last of file rows or columns through every
// operation since the last save. It is not valid when nothing of it is left.
func (sheet *Sheet) mapSpan(first int, last int, rows bool) (int, int, bool) {
	valid := true
	for _, operation := range sheet.operations {
		if operation.onRows() != rows {
			continue
		}
		if first, last, valid = operation.adjust(first, last); !valid {
			return 0, 0, false
		}
	}

	return first, last, true
}

func (sheet *Sheet) movesColumns() bool {
	return slices.ContainsFunc(sheet.operations, func(operation structureOperation) bool { return !operation.onRows() })
}

// shiftLayout moves merged areas and, for column operations, column widths.
func (sheet *Sheet) shiftLayout(operation structureOperation) {
	var merges []Range
	for _, merge := range sheet.Merges {
		if moved, valid := operation.moveRange(merge); valid && moved.CellCount() > 1 {
			merges = append(merges, moved)
		}
	}
	sheet.Merges = merges

	if operation.onRows() {
		return
	}
	widths := make(map[int]int, len(sheet.ColumnWidths))
	for column, width := range sheet.ColumnWidths {
		if moved, kept := operation.move(column); kept {
			widths[moved] = width
		}
	}
	sheet.ColumnWidths = widths
}

// tokenRewrite is what happens to one reference of a formula.
type tokenRewrite struct {
	text string
	// withPrefix: text replaces the sheet prefix too.
	withPrefix bool
	changed    bool
	// outdated: the reference lost cells, so the stored result is wrong.
	outdated bool
}

// rewriteToken moves a reference that points into the sheet the operation ran on.
func (operation structureOperation) rewriteToken(token referenceToken, onSameSheet bool, sheetName string) tokenRewrite {
	reference := token.reference
	if !(reference.sheetName == "" && onSameSheet) && !strings.EqualFold(reference.sheetName, sheetName) {
		return tokenRewrite{}
	}
	if operation.onRows() && token.wholeColumns {
		return tokenRewrite{outdated: !operation.inserts()}
	}

	low, high := &reference.first.position, &reference.last.position
	coordinate := func(position *Position) *int {
		if operation.onRows() {
			return &position.Row
		}

		return &position.Column
	}
	if *coordinate(low) > *coordinate(high) {
		low, high = high, low
	}

	losesCells := !operation.inserts() && *coordinate(low) < operation.index+operation.count && *coordinate(high) >= operation.index
	first, last, valid := operation.adjust(*coordinate(low), *coordinate(high))
	if !valid {
		return tokenRewrite{text: brokenReference, changed: true, outdated: true}
	}
	if first == *coordinate(low) && last == *coordinate(high) {
		return tokenRewrite{outdated: losesCells}
	}
	*coordinate(low), *coordinate(high) = first, last
	token.reference = reference

	return tokenRewrite{text: token.text(), changed: true, outdated: losesCells}
}

// rewriteFormulas runs rewrite over every reference of every formula in the
// workbook, hidden sheets included, and returns the cells it touched.
func (book *Workbook) rewriteFormulas(rewrite func(formulaSheet *Sheet, token referenceToken) tokenRewrite) []formulaEdit {
	var edits []formulaEdit

	for _, sheet := range book.allSheets() {
		for position := range sheet.formulas {
			cell := sheet.Cells[position]
			if cell.Formula == "" {
				continue
			}

			outdated := false
			text := rewriteFormula(cell.Formula, func(token referenceToken) (string, bool, bool) {
				result := rewrite(sheet, token)
				outdated = outdated || result.outdated

				return result.text, result.withPrefix, result.changed
			})
			if text == cell.Formula && (!outdated || cell.outdated) {
				continue
			}

			edit := formulaEdit{sheet: sheet, position: position, before: cell}
			cell.outdated = cell.outdated || outdated
			if text != cell.Formula {
				cell.Formula, cell.formulaChanged = text, true
				if cell.Uncalculated {
					cell.Display = "=" + text
					cell.Raw = cell.Display
				}
			}
			edit.after = cell
			edits = append(edits, edit)

			sheet.Cells[position] = cell
			sheet.formulas[position] = dependenciesOfText(text)
		}
	}

	return edits
}

func (book *Workbook) applyFormulaEdits(edits []formulaEdit, after bool) {
	for _, edit := range edits {
		cell := edit.before
		if after {
			cell = edit.after
		}
		edit.sheet.Cells[edit.position] = cell
		edit.sheet.formulas[edit.position] = dependenciesOfText(cell.Formula)
	}
}

type SheetChangeKind int

const (
	SheetAdded SheetChangeKind = iota + 1
	SheetDeleted
	SheetRenamed
)

// SheetChange is a sheet added, deleted or renamed, kept so it can be undone.
type SheetChange struct {
	Kind  SheetChangeKind
	Index int

	sheet         *Sheet
	before        string
	after         string
	formulaEdits  []formulaEdit
	wasStructured bool
}

// AddSheet appends an empty sheet named after the first free "SheetN".
func (book *Workbook) AddSheet() SheetChange {
	name := ""
	for number := 1; name == "" || book.sheetNamed(name) != nil; number++ {
		name = fmt.Sprintf("Sheet%d", number)
	}

	sheet := &Sheet{
		Name:         name,
		Cells:        make(map[Position]Cell),
		ColumnWidths: make(map[int]int),
		mergeIndexes: make(map[Position]int),
		formulas:     make(map[Position]formulaDependencies),
		changed:      make(map[Position]struct{}),
		removed:      make(map[Position]struct{}),
	}
	change := SheetChange{Kind: SheetAdded, Index: len(book.Sheets), sheet: sheet, wasStructured: book.structured}
	book.Sheets = append(book.Sheets, sheet)
	book.structured = true

	return change
}

// DeleteSheet removes a sheet. Formulas that read it get a broken reference,
// as they do in every spreadsheet.
func (book *Workbook) DeleteSheet(sheetIndex int) (SheetChange, error) {
	sheet := book.Sheets[sheetIndex]
	if len(book.Sheets) == 1 {
		return SheetChange{}, ErrLastSheet
	}
	if reason := book.WorkbookBlocker(); reason != "" && sheet.partName != "" {
		return SheetChange{}, blocked(reason)
	}
	if sheet.hasParts {
		return SheetChange{}, ErrSheetAttachments
	}

	change := SheetChange{Kind: SheetDeleted, Index: sheetIndex, sheet: sheet, wasStructured: book.structured}
	book.Sheets = slices.Delete(book.Sheets, sheetIndex, sheetIndex+1)
	book.setDeleted(sheet, true)
	book.structured = true
	change.formulaEdits = book.rewriteFormulas(func(_ *Sheet, token referenceToken) tokenRewrite {
		if !strings.EqualFold(token.reference.sheetName, sheet.Name) {
			return tokenRewrite{}
		}

		return tokenRewrite{text: brokenReference, withPrefix: true, changed: true, outdated: true}
	})

	return change, nil
}

// RenameSheet gives a sheet a new name and updates the formulas that mention it.
func (book *Workbook) RenameSheet(sheetIndex int, name string) (SheetChange, error) {
	sheet := book.Sheets[sheetIndex]
	if err := validateSheetName(name); err != nil {
		return SheetChange{}, err
	}
	if other := book.sheetNamed(name); other != nil && other != sheet {
		return SheetChange{}, ErrSheetNameTaken
	}
	if reason := book.WorkbookBlocker(); reason != "" && sheet.partName != "" {
		return SheetChange{}, blocked(reason)
	}

	change := SheetChange{Kind: SheetRenamed, Index: sheetIndex, sheet: sheet, before: sheet.Name, after: name, wasStructured: book.structured}
	change.formulaEdits = book.rewriteFormulas(func(_ *Sheet, token referenceToken) tokenRewrite {
		if !strings.EqualFold(token.reference.sheetName, sheet.Name) {
			return tokenRewrite{}
		}

		return tokenRewrite{text: sheetPrefix(name) + token.text(), withPrefix: true, changed: true}
	})
	sheet.Name = name
	book.structured = true

	return change, nil
}

func validateSheetName(name string) error {
	length := len([]rune(name))
	if length == 0 || length > maximumSheetNameLength || strings.ContainsAny(name, `\/?*[]:`) ||
		strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'") || strings.TrimSpace(name) == "" {
		return ErrSheetName
	}
	for _, character := range name {
		if character < 0x20 || character == 0x7f {
			return ErrSheetName
		}
	}

	return nil
}

// RestoreSheetChange undoes a sheet change, or with after set applies it again.
func (book *Workbook) RestoreSheetChange(change SheetChange, after bool) {
	present := (change.Kind == SheetAdded) == after

	switch change.Kind {
	case SheetRenamed:
		change.sheet.Name = change.before
		if after {
			change.sheet.Name = change.after
		}
	default:
		if present {
			book.Sheets = slices.Insert(book.Sheets, change.Index, change.sheet)
		} else {
			book.Sheets = slices.Delete(book.Sheets, change.Index, change.Index+1)
		}
		book.setDeleted(change.sheet, !present)
	}

	book.applyFormulaEdits(change.formulaEdits, after)
	book.structured = after || change.wasStructured
}

// setDeleted records whether a sheet of the file is gone, so a save removes its part.
func (book *Workbook) setDeleted(sheet *Sheet, deleted bool) {
	book.deleted = slices.DeleteFunc(book.deleted, func(candidate *Sheet) bool { return candidate == sheet })
	if deleted && sheet.partName != "" {
		book.deleted = append(book.deleted, sheet)
	}
}
