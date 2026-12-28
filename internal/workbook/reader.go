package workbook

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
)

const (
	// Limits that keep a hostile or broken file from exhausting memory.
	maximumPartBytes  = 256 << 20
	maximumCells      = 2_000_000
	maximumMergeCells = 500_000

	minimumColumnWidth = 2
	maximumColumnWidth = 80
)

var (
	ErrNotWorkbook  = errors.New("not an .xlsx workbook")
	ErrPartTooLarge = errors.New("spreadsheet part exceeds the size limit")
	ErrNoSheets     = errors.New("the workbook has no readable sheets")
)

type xmlWorkbook struct {
	Properties struct {
		Date1904 string `xml:"date1904,attr"`
	} `xml:"workbookPr"`
	Sheets []struct {
		Name           string `xml:"name,attr"`
		State          string `xml:"state,attr"`
		RelationshipID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
	} `xml:"sheets>sheet"`
	DefinedNames []struct{} `xml:"definedNames>definedName"`
}

// Features that hold cell ranges gogo-sheets does not read, by element name.
var sheetRangeFeatures = map[string]string{
	"conditionalFormatting": "conditional formatting",
	"dataValidations":       "data validation",
	"autoFilter":            "a filter",
	"sortState":             "a filter",
	"tableParts":            "a table",
	"hyperlinks":            "links",
	"drawing":               "charts or images",
	"legacyDrawing":         "comments",
	"oleObjects":            "embedded objects",
	"controls":              "form controls",
	"protectedRanges":       "protected ranges",
	"rowBreaks":             "page breaks",
	"colBreaks":             "page breaks",
	"scenarios":             "scenarios",
	"customSheetViews":      "custom views",
	"ignoredErrors":         "ignored-error ranges",
	"extLst":                "extended features",
}

// Parts that refer to cells from outside the sheets, by folder.
var workbookRangeParts = map[string]string{
	"xl/charts/":        "charts",
	"xl/chartsheets/":   "chart sheets",
	"xl/pivotTables/":   "pivot tables",
	"xl/pivotCache/":    "pivot tables",
	"xl/externalLinks/": "links to other workbooks",
	"xl/slicers/":       "slicers",
	"xl/timelines/":     "timelines",
}

const (
	blockerNames        = "named ranges"
	blockerOpaque       = "formulas that use names, tables or other workbooks"
	blockerArrays       = "array formulas"
	blockerUnreadSheets = "a sheet that could not be read"
	blockerTruncated    = "more cells than gogo-sheets loads"
	blockerMerges       = "more merged cells than gogo-sheets loads"
)

type xmlRelationships struct {
	Relationships []struct {
		ID     string `xml:"Id,attr"`
		Type   string `xml:"Type,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

type xmlStringItem struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (item xmlStringItem) text() string {
	if len(item.Runs) == 0 {
		return decodeEscapes(item.Text)
	}

	var joined strings.Builder
	joined.WriteString(item.Text)
	for _, run := range item.Runs {
		joined.WriteString(run.Text)
	}

	return decodeEscapes(joined.String())
}

type xmlFormula struct {
	Text        string `xml:",chardata"`
	Type        string `xml:"t,attr"`
	SharedIndex *int   `xml:"si,attr"`
}

type xmlCell struct {
	Reference string         `xml:"r,attr"`
	Type      string         `xml:"t,attr"`
	FormatID  int            `xml:"s,attr"`
	Value     *string        `xml:"v"`
	Inline    *xmlStringItem `xml:"is"`
	Formula   *xmlFormula    `xml:"f"`
}

type xmlRow struct {
	Number int       `xml:"r,attr"`
	Cells  []xmlCell `xml:"c"`
}

type xmlColumn struct {
	Minimum int     `xml:"min,attr"`
	Maximum int     `xml:"max,attr"`
	Width   float64 `xml:"width,attr"`
}

type xmlMerge struct {
	Reference string `xml:"ref,attr"`
}

type cappedPart struct {
	source    io.ReadCloser
	remaining int64
}

func (part *cappedPart) Read(buffer []byte) (int, error) {
	if part.remaining <= 0 {
		return 0, ErrPartTooLarge
	}
	if int64(len(buffer)) > part.remaining {
		buffer = buffer[:part.remaining]
	}

	count, err := part.source.Read(buffer)
	part.remaining -= int64(count)

	return count, err
}

func (part *cappedPart) Close() error {
	return part.source.Close()
}

type packageReader struct {
	parts          map[string]*zip.File
	sharedStrings  []string
	styles         styleSheet
	usesDate1904   bool
	remainingCells int
	blockers       []string
}

func (reader *packageReader) block(reason string) {
	for _, known := range reader.blockers {
		if known == reason {
			return
		}
	}
	reader.blockers = append(reader.blockers, reason)
}

// sharedFormula is the cell that carries the text of a formula other cells reuse.
type sharedFormula struct {
	position Position
	text     string
}

// Open reads the .xlsx file at path.
func Open(filePath string) (*Workbook, error) {
	source, err := describeSource(filePath)
	if err != nil {
		return nil, err
	}

	archive, err := zip.OpenReader(source.path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotWorkbook, err)
	}
	defer archive.Close()

	book, err := read(&archive.Reader)
	if err != nil {
		return nil, err
	}
	book.source = source

	return book, nil
}

// Read reads an .xlsx file held in memory or any other random-access source.
func Read(source io.ReaderAt, size int64) (*Workbook, error) {
	archive, err := zip.NewReader(source, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotWorkbook, err)
	}

	return read(archive)
}

func read(archive *zip.Reader) (*Workbook, error) {
	reader := &packageReader{parts: make(map[string]*zip.File, len(archive.File)), remainingCells: maximumCells}
	for _, file := range archive.File {
		reader.parts[strings.TrimPrefix(file.Name, "/")] = file
	}

	var manifest xmlWorkbook
	if found, err := reader.decode("xl/workbook.xml", &manifest); err != nil || !found {
		return nil, errors.Join(ErrNotWorkbook, err)
	}
	reader.usesDate1904 = manifest.Properties.Date1904 == "1" || manifest.Properties.Date1904 == "true"

	var relationships xmlRelationships
	if _, err := reader.decode("xl/_rels/workbook.xml.rels", &relationships); err != nil {
		return nil, fmt.Errorf("read workbook relationships: %w", err)
	}
	sheetTargets := make(map[string]string)
	targetsByType := make(map[string]string)
	for _, relationship := range relationships.Relationships {
		target := resolveTarget(relationship.Target)
		sheetTargets[relationship.ID] = target
		targetsByType[path.Base(relationship.Type)] = target
	}

	if err := reader.readSharedStrings(targetOr(targetsByType, "sharedStrings", "xl/sharedStrings.xml")); err != nil {
		return nil, fmt.Errorf("read shared strings: %w", err)
	}

	var theme xmlTheme
	if _, err := reader.decode(targetOr(targetsByType, "theme", "xl/theme/theme1.xml"), &theme); err != nil {
		return nil, fmt.Errorf("read theme: %w", err)
	}
	var styles xmlStyles
	if _, err := reader.decode(targetOr(targetsByType, "styles", "xl/styles.xml"), &styles); err != nil {
		return nil, fmt.Errorf("read styles: %w", err)
	}
	reader.styles = buildStyleSheet(styles, theme.colors())

	if len(manifest.DefinedNames) > 0 {
		reader.block(blockerNames)
	}
	for name := range reader.parts {
		for folder, reason := range workbookRangeParts {
			if strings.HasPrefix(name, folder) {
				reader.block(reason)
			}
		}
	}

	book := &Workbook{styles: reader.styles, usesDate1904: reader.usesDate1904}
	for sheetIndex, entry := range manifest.Sheets {
		isHidden := entry.State == "hidden" || entry.State == "veryHidden"

		target, known := sheetTargets[entry.RelationshipID]
		if !known {
			target = fmt.Sprintf("xl/worksheets/sheet%d.xml", sheetIndex+1)
		}

		sheet, warning, err := reader.readSheet(entry.Name, target)
		if err != nil {
			reader.block(blockerUnreadSheets)
			if !isHidden {
				book.Warnings = append(book.Warnings, fmt.Sprintf("sheet %d could not be read: %v", sheetIndex+1, err))
			}

			continue
		}
		if warning != "" {
			book.Warnings = append(book.Warnings, fmt.Sprintf("sheet %d: %s", sheetIndex+1, warning))
		}
		sheet.relationshipID = entry.RelationshipID

		if isHidden {
			book.hidden = append(book.hidden, sheet)
		} else {
			book.Sheets = append(book.Sheets, sheet)
		}
	}

	if len(book.Sheets) == 0 {
		return nil, ErrNoSheets
	}
	book.blockers = reader.blockers
	book.truncated = reader.remainingCells == 0
	book.RefreshStale()

	return book, nil
}

func targetOr(targetsByType map[string]string, relationshipType string, fallback string) string {
	if target, known := targetsByType[relationshipType]; known {
		return target
	}

	return fallback
}

// Relationship targets are relative to the xl folder unless they start with a slash.
func resolveTarget(target string) string {
	if absolute, isAbsolute := strings.CutPrefix(target, "/"); isAbsolute {
		return path.Clean(absolute)
	}

	return path.Join("xl", target)
}

func (reader *packageReader) open(name string) (io.ReadCloser, bool, error) {
	file, found := reader.parts[name]
	if !found {
		return nil, false, nil
	}

	source, err := file.Open()
	if err != nil {
		return nil, true, err
	}

	return &cappedPart{source: source, remaining: maximumPartBytes}, true, nil
}

func (reader *packageReader) decode(name string, target any) (bool, error) {
	part, found, err := reader.open(name)
	if err != nil || !found {
		return found, err
	}
	defer part.Close()

	if err := xml.NewDecoder(part).Decode(target); err != nil {
		return true, fmt.Errorf("%s: %w", name, err)
	}

	return true, nil
}

// forEachElement streams a part and calls visit for every start element, so a
// large sheet is never held in memory as a whole document.
func (reader *packageReader) forEachElement(name string, visit func(decoder *xml.Decoder, start xml.StartElement) (bool, error)) (bool, error) {
	part, found, err := reader.open(name)
	if err != nil || !found {
		return found, err
	}
	defer part.Close()

	decoder := xml.NewDecoder(part)
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		if err != nil {
			return true, err
		}

		start, isStart := token.(xml.StartElement)
		if !isStart {
			continue
		}

		proceed, err := visit(decoder, start)
		if err != nil || !proceed {
			return true, err
		}
	}
}

func (reader *packageReader) readSharedStrings(name string) error {
	_, err := reader.forEachElement(name, func(decoder *xml.Decoder, start xml.StartElement) (bool, error) {
		if start.Name.Local != "si" {
			return true, nil
		}

		var item xmlStringItem
		if err := decoder.DecodeElement(&item, &start); err != nil {
			return false, err
		}
		reader.sharedStrings = append(reader.sharedStrings, item.text())

		return true, nil
	})

	return err
}

func (reader *packageReader) readSheet(name string, target string) (*Sheet, string, error) {
	sheet := &Sheet{
		Name:         name,
		Cells:        make(map[Position]Cell),
		ColumnWidths: make(map[int]int),
		mergeIndexes: make(map[Position]int),
		partName:     target,
		fileName:     name,
		formulas:     make(map[Position]formulaDependencies),
		changed:      make(map[Position]struct{}),
		removed:      make(map[Position]struct{}),
	}
	_, sheet.hasParts = reader.parts[path.Join(path.Dir(target), "_rels", path.Base(target)+".rels")]
	warning := ""
	previousRow := -1
	sharedFormulas := make(map[int]sharedFormula)

	found, err := reader.forEachElement(target, func(decoder *xml.Decoder, start xml.StartElement) (bool, error) {
		if reason, blocks := sheetRangeFeatures[start.Name.Local]; blocks {
			sheet.block(reason)
		}

		switch start.Name.Local {
		case "col":
			var column xmlColumn
			if err := decoder.DecodeElement(&column, &start); err != nil {
				return false, err
			}
			sheet.addColumnWidth(column)
		case "mergeCell":
			var merge xmlMerge
			if err := decoder.DecodeElement(&merge, &start); err != nil {
				return false, err
			}
			sheet.addMerge(merge.Reference)
		case "row":
			var row xmlRow
			if err := decoder.DecodeElement(&row, &start); err != nil {
				return false, err
			}

			rowIndex := row.Number - 1
			if row.Number <= 0 {
				rowIndex = previousRow + 1
			}
			if rowIndex >= maximumRows {
				return true, nil
			}
			previousRow = rowIndex

			if !reader.addRow(sheet, rowIndex, row.Cells, sharedFormulas) {
				warning = fmt.Sprintf("only the first %d cells of the workbook are shown", maximumCells)
				reader.block(blockerTruncated)

				return false, nil
			}
		}

		return true, nil
	})
	if err != nil {
		return nil, "", err
	}
	if !found {
		return nil, "", fmt.Errorf("part %q is missing", target)
	}

	return sheet, warning, nil
}

func (reader *packageReader) addRow(sheet *Sheet, rowIndex int, cells []xmlCell, sharedFormulas map[int]sharedFormula) bool {
	previousColumn := -1

	for _, source := range cells {
		position := Position{Row: rowIndex, Column: previousColumn + 1}
		if parsed, valid := ParsePosition(source.Reference); valid {
			position.Column = parsed.Column
		}
		if position.Column >= maximumColumns {
			break
		}
		previousColumn = position.Column

		isShared := reader.resolveSharedFormula(&source, position, sharedFormulas)

		cell, hasContent := reader.convertCell(source)
		if !hasContent {
			continue
		}
		if reader.remainingCells == 0 {
			return false
		}
		reader.remainingCells--

		cell.fromFile, cell.source, cell.sharedFormula = true, position, isShared
		sheet.Cells[position] = cell
		sheet.RowCount = max(sheet.RowCount, position.Row+1)
		sheet.ColumnCount = max(sheet.ColumnCount, position.Column+1)
		if cell.HasFormula {
			sheet.formulas[position] = reader.dependenciesOf(cell)
		}
	}

	return true
}

// resolveSharedFormula gives a cell that reuses another cell's formula its own
// text, with the references moved as far as the cell is from the owner.
func (reader *packageReader) resolveSharedFormula(source *xmlCell, position Position, sharedFormulas map[int]sharedFormula) (isShared bool) {
	formula := source.Formula
	if formula == nil {
		return false
	}
	if formula.Type == "array" || formula.Type == "dataTable" {
		reader.block(blockerArrays)
	}
	if formula.Type != "shared" || formula.SharedIndex == nil {
		return false
	}

	text := strings.TrimSpace(formula.Text)
	if text != "" {
		sharedFormulas[*formula.SharedIndex] = sharedFormula{position: position, text: text}

		return true
	}

	owner, known := sharedFormulas[*formula.SharedIndex]
	if !known {
		reader.block(blockerOpaque)

		return true
	}
	formula.Text = shiftFormula(owner.text, position.Row-owner.position.Row, position.Column-owner.position.Column)

	return true
}

func (reader *packageReader) dependenciesOf(cell Cell) formulaDependencies {
	if cell.Formula == "" {
		return formulaDependencies{everything: true}
	}

	scanned := scanFormula(cell.Formula)
	if scanned.opaque {
		reader.block(blockerOpaque)
	}

	return parseDependencies(cell.Formula)
}

func (reader *packageReader) convertCell(source xmlCell) (Cell, bool) {
	format := reader.styles.format(source.FormatID)
	cell := Cell{Style: format.style, FormatID: source.FormatID}
	value, stored := "", ""
	if source.Value != nil {
		stored = *source.Value
		value = strings.TrimSpace(stored)
	}
	if source.Formula != nil {
		cell.HasFormula = true
		cell.Formula = strings.TrimSpace(source.Formula.Text)
		if source.Value == nil {
			cell.Uncalculated = true
			cell.Display = "=" + cell.Formula
			cell.Raw = cell.Display

			return cell, true
		}
	}

	switch source.Type {
	case "s":
		stringIndex, err := strconv.Atoi(value)
		if err == nil && stringIndex >= 0 && stringIndex < len(reader.sharedStrings) {
			cell.Display = reader.sharedStrings[stringIndex]
		}
	case "inlineStr":
		if source.Inline != nil {
			cell.Display = source.Inline.text()
		}
	case "str":
		cell.Display = decodeEscapes(stored)
	case "b":
		cell.Kind = KindBoolean
		cell.Display = "FALSE"
		if value == "1" {
			cell.Display = "TRUE"
		}
	case "e":
		cell.Kind = KindError
		cell.Display = value
	case "d":
		cell.Kind = KindDate
		cell.Display = value
	default:
		number, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			cell.Display = value
			break
		}
		cell.Number = number
		cell.Raw = formatGeneralNumber(number)
		if format.number.kind == formatText {
			cell.Display = cell.Raw
			break
		}
		cell.Display, cell.Kind = format.number.render(number, reader.usesDate1904)
	}

	if cell.Raw == "" || cell.Kind == KindDate {
		cell.Raw = cell.Display
	}

	hasFill := cell.Style != nil && cell.Style.FillColor != nil

	return cell, cell.Display != "" || hasFill || cell.HasFormula
}

func (sheet *Sheet) block(reason string) {
	for _, known := range sheet.blockers {
		if known == reason {
			return
		}
	}
	sheet.blockers = append(sheet.blockers, reason)
}

func (sheet *Sheet) addColumnWidth(column xmlColumn) {
	if column.Width <= 0 || column.Minimum < 1 {
		return
	}

	width := min(max(int(math.Round(column.Width)), minimumColumnWidth), maximumColumnWidth)
	for columnNumber := column.Minimum; columnNumber <= min(column.Maximum, maximumColumns); columnNumber++ {
		sheet.ColumnWidths[columnNumber-1] = width
	}
}

func (sheet *Sheet) addMerge(reference string) {
	merge, valid := ParseRange(reference)
	if !valid || merge.CellCount() < 2 {
		return
	}
	if len(sheet.mergeIndexes)+merge.CellCount() > maximumMergeCells {
		sheet.block(blockerMerges)

		return
	}

	sheet.Merges = append(sheet.Merges, merge)
	for row := merge.First.Row; row <= merge.Last.Row; row++ {
		for column := merge.First.Column; column <= merge.Last.Column; column++ {
			sheet.mergeIndexes[Position{Row: row, Column: column}] = len(sheet.Merges) - 1
		}
	}
}

const escapeLength = len("_x0000_")

// decodeEscapes turns the _xHHHH_ form, used for characters XML cannot carry, back into the character.
func decodeEscapes(text string) string {
	if !strings.Contains(text, "_x") {
		return text
	}

	var decoded strings.Builder
	for offset := 0; offset < len(text); {
		if offset+escapeLength <= len(text) && text[offset] == '_' && text[offset+1] == 'x' && text[offset+escapeLength-1] == '_' {
			if code, err := strconv.ParseUint(text[offset+2:offset+escapeLength-1], 16, 16); err == nil {
				decoded.WriteRune(rune(code))
				offset += escapeLength

				continue
			}
		}
		decoded.WriteByte(text[offset])
		offset++
	}

	return decoded.String()
}
