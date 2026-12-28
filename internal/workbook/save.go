package workbook

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var (
	ErrNoSourceFile   = errors.New("this workbook was not opened from a file")
	ErrChangedOnDisk  = errors.New("the file changed on disk since it was opened; reopen it before saving")
	ErrSaveUnverified = errors.New("the saved file did not read back as expected; the original was left untouched")
)

const (
	workbookPartName      = "xl/workbook.xml"
	relationshipsPartName = "xl/_rels/workbook.xml.rels"
	contentTypesPartName  = "[Content_Types].xml"

	relationshipsNamespace    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	worksheetRelationshipType = relationshipsNamespace + "/worksheet"
	worksheetContentType      = "application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"

	emptySheetPart = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`
)

func attributePattern(name string) *regexp.Regexp {
	return regexp.MustCompile(`\s+` + name + `\s*=\s*("[^"]*"|'[^']*')`)
}

var (
	referenceAttribute       = attributePattern("r")
	spansAttribute           = attributePattern("spans")
	minimumAttribute         = attributePattern("min")
	maximumAttribute         = attributePattern("max")
	nameAttribute            = attributePattern("name")
	activeTabAttribute       = attributePattern("activeTab")
	firstSheetAttribute      = attributePattern("firstSheet")
	fullCalculationAttribute = attributePattern("fullCalcOnLoad")

	relationshipPrefix = regexp.MustCompile(`\s([^\s=:"']+):id\s*=`)
)

// setAttribute returns the start tag with the attribute set to value.
func setAttribute(tag []byte, pattern *regexp.Regexp, name string, value string) []byte {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(value))
	assignment := fmt.Sprintf(` %s="%s"`, name, escaped.Bytes())

	location := pattern.FindIndex(tag)
	if location == nil {
		closing := len(tag) - 1
		if isSelfClosing(tag) {
			closing--
		}
		location = []int{closing, closing}
	}

	return slices.Concat(tag[:location[0]], []byte(assignment), tag[location[1]:])
}

type addedSheet struct {
	sheet          *Sheet
	partName       string
	relationshipID string
}

// savePlan is everything a save changes in the file, decided before a byte is written.
type savePlan struct {
	rewrites map[string]*Sheet
	added    []addedSheet
	// renamed and deleted sheets, by relationship id.
	renamed map[string]string
	deleted map[string]struct{}
	// droppedParts are left out of the new file, with their relationship and content type.
	droppedParts  map[string]struct{}
	dropCalcChain bool
	recalculate   bool
}

func (plan *savePlan) changesPackage() bool {
	return len(plan.added) > 0 || len(plan.droppedParts) > 0
}

func (plan *savePlan) changesWorkbookPart() bool {
	return plan.recalculate || len(plan.added) > 0 || len(plan.deleted) > 0 || len(plan.renamed) > 0
}

// Save writes the changes back to the file the workbook was opened from. Only
// what changed is rewritten; every other byte of every part is copied as it
// is, so what gogo-sheets does not show (charts, borders, formulas) survives.
// After a save the workbook is the file read again, so changes made before it
// cannot be restored any more.
func (book *Workbook) Save() error {
	if book.source.path == "" {
		return ErrNoSourceFile
	}

	information, unchanged := book.source.unchanged()
	if !unchanged {
		return ErrChangedOnDisk
	}

	archive, err := zip.OpenReader(book.source.path)
	if err != nil {
		return fmt.Errorf("reopen the file: %w", err)
	}
	defer archive.Close()

	plan, err := book.planSave(&archive.Reader)
	if err != nil {
		return err
	}

	// Same folder as the file, so the final rename cannot cross file systems.
	temporary, err := os.CreateTemp(filepath.Dir(book.source.path), ".gogo-sheets-*.tmp")
	if err != nil {
		return fmt.Errorf("create the temporary file: %w", err)
	}
	renamed := false
	defer func() {
		_ = temporary.Close()
		if !renamed {
			_ = os.Remove(temporary.Name())
		}
	}()

	if err := plan.writeArchive(temporary, &archive.Reader); err != nil {
		return err
	}
	if err := temporary.Chmod(information.Mode().Perm()); err != nil {
		return fmt.Errorf("set the file permissions: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("write the temporary file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("write the temporary file: %w", err)
	}

	saved, err := book.verifySaved(temporary.Name())
	if err != nil {
		return err
	}

	if err := os.Rename(temporary.Name(), book.source.path); err != nil {
		return fmt.Errorf("replace the file: %w", err)
	}
	renamed = true

	saved.source = book.source
	if source, err := describeSource(book.source.path); err == nil {
		saved.source = source
	}
	*book = *saved

	return nil
}

func (book *Workbook) planSave(archive *zip.Reader) (*savePlan, error) {
	plan := &savePlan{
		rewrites:      make(map[string]*Sheet),
		renamed:       make(map[string]string),
		deleted:       make(map[string]struct{}),
		droppedParts:  make(map[string]struct{}),
		dropCalcChain: book.structured,
		recalculate:   book.structured,
	}

	var newSheets []*Sheet
	for _, sheet := range book.allSheets() {
		if sheet.partName == "" {
			newSheets = append(newSheets, sheet)

			continue
		}
		if sheet.Name != sheet.fileName {
			plan.renamed[sheet.relationshipID] = sheet.Name
		}

		rewrite := len(sheet.changed) > 0 || len(sheet.removed) > 0 || len(sheet.operations) > 0
		for position := range sheet.formulas {
			cell := sheet.Cells[position]
			if cell.Stale && !cell.Uncalculated {
				rewrite, plan.recalculate = true, true
			}
			rewrite = rewrite || cell.formulaChanged
		}
		if rewrite {
			plan.rewrites[sheet.partName] = sheet
		}
	}
	for _, sheet := range book.deleted {
		plan.deleted[sheet.relationshipID] = struct{}{}
		plan.droppedParts[sheet.partName] = struct{}{}
	}

	if !plan.dropCalcChain && len(newSheets) == 0 {
		return plan, nil
	}

	var relationships xmlRelationships
	usedIDs := make(map[string]struct{})
	usedParts := make(map[string]struct{}, len(archive.File))
	for _, file := range archive.File {
		name := strings.TrimPrefix(file.Name, "/")
		usedParts[strings.ToLower(name)] = struct{}{}
		if name != relationshipsPartName {
			continue
		}

		content, err := readPart(file)
		if err == nil {
			err = xml.Unmarshal(content, &relationships)
		}
		if err != nil {
			return nil, fmt.Errorf("read workbook relationships: %w", err)
		}
	}
	for _, relationship := range relationships.Relationships {
		usedIDs[relationship.ID] = struct{}{}
		if plan.dropCalcChain && path.Base(relationship.Type) == "calcChain" {
			plan.droppedParts[resolveTarget(relationship.Target)] = struct{}{}
		}
	}

	for _, sheet := range newSheets {
		plan.added = append(plan.added, addedSheet{
			sheet:          sheet,
			partName:       firstUnused(usedParts, "xl/worksheets/sheet%d.xml"),
			relationshipID: firstUnused(usedIDs, "rId%d"),
		})
	}

	return plan, nil
}

func firstUnused(used map[string]struct{}, pattern string) string {
	for number := 1; ; number++ {
		candidate := fmt.Sprintf(pattern, number)
		if _, taken := used[strings.ToLower(candidate)]; taken {
			continue
		}
		if _, taken := used[candidate]; taken {
			continue
		}
		used[candidate] = struct{}{}
		used[strings.ToLower(candidate)] = struct{}{}

		return candidate
	}
}

func (plan *savePlan) patchFor(name string) func(raw []byte) ([]byte, error) {
	sheet, isRewritten := plan.rewrites[name]

	switch {
	case isRewritten:
		return func(raw []byte) ([]byte, error) { return rewriteSheet(raw, sheet) }
	case name == workbookPartName && plan.changesWorkbookPart():
		return plan.patchWorkbook
	case name == relationshipsPartName && plan.changesPackage():
		return plan.patchRelationships
	case name == contentTypesPartName && plan.changesPackage():
		return plan.patchContentTypes
	}

	return nil
}

func (plan *savePlan) writeArchive(destination io.Writer, archive *zip.Reader) error {
	writer := zip.NewWriter(destination)

	writePart := func(header *zip.FileHeader, content []byte) error {
		part, err := writer.CreateHeader(header)
		if err != nil {
			return fmt.Errorf("add %s: %w", header.Name, err)
		}
		if _, err := part.Write(content); err != nil {
			return fmt.Errorf("write %s: %w", header.Name, err)
		}

		return nil
	}

	for _, file := range archive.File {
		name := strings.TrimPrefix(file.Name, "/")
		if _, dropped := plan.droppedParts[name]; dropped {
			continue
		}

		patch := plan.patchFor(name)
		if patch == nil {
			if err := writer.Copy(file); err != nil {
				return fmt.Errorf("copy %s: %w", name, err)
			}

			continue
		}

		content, err := readPart(file)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if content, err = patch(content); err != nil {
			return fmt.Errorf("rewrite %s: %w", name, err)
		}
		if err := writePart(&zip.FileHeader{Name: file.Name, Method: zip.Deflate, Modified: file.Modified}, content); err != nil {
			return err
		}
	}

	for _, added := range plan.added {
		content, err := rewriteSheet([]byte(emptySheetPart), added.sheet)
		if err != nil {
			return fmt.Errorf("write %s: %w", added.partName, err)
		}
		if err := writePart(&zip.FileHeader{Name: added.partName, Method: zip.Deflate}, content); err != nil {
			return err
		}
	}

	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish the archive: %w", err)
	}

	return nil
}

func readPart(file *zip.File) ([]byte, error) {
	source, err := file.Open()
	if err != nil {
		return nil, err
	}
	part := &cappedPart{source: source, remaining: maximumPartBytes}
	defer part.Close()

	return io.ReadAll(part)
}

// verifySaved reads the new file back and compares it with the workbook in
// memory before the original is replaced.
func (book *Workbook) verifySaved(filePath string) (*Workbook, error) {
	saved, err := Open(filePath)
	if err != nil {
		return nil, errors.Join(ErrSaveUnverified, err)
	}

	sheets, savedSheets := book.allSheets(), saved.allSheets()
	if len(sheets) != len(savedSheets) || len(book.Sheets) != len(saved.Sheets) {
		return nil, fmt.Errorf("%w: sheets", ErrSaveUnverified)
	}

	for sheetIndex, sheet := range sheets {
		savedSheet := savedSheets[sheetIndex]
		if sheet.Name != savedSheet.Name || !sameMerges(sheet.Merges, savedSheet.Merges) {
			return nil, fmt.Errorf("%w: sheet %d", ErrSaveUnverified, sheetIndex+1)
		}

		// A workbook cut short at the cell limit is cut at another cell once
		// cells were added, so only the edited cells can be compared.
		positions := sheet.changed
		if !book.truncated {
			positions = make(map[Position]struct{}, len(sheet.Cells))
			for position := range sheet.Cells {
				positions[position] = struct{}{}
			}
			for position := range savedSheet.Cells {
				positions[position] = struct{}{}
			}
		}
		for position := range positions {
			if !sameValue(sheet.current(position), savedSheet.current(position)) {
				return nil, fmt.Errorf("%w: sheet %d cell %s", ErrSaveUnverified, sheetIndex+1, position.Reference())
			}
		}
	}

	return saved, nil
}

func sameMerges(first []Range, second []Range) bool {
	if len(first) != len(second) {
		return false
	}
	known := make(map[Range]struct{}, len(first))
	for _, merge := range first {
		known[merge] = struct{}{}
	}
	for _, merge := range second {
		if _, found := known[merge]; !found {
			return false
		}
	}

	return true
}

// patchElements copies an XML part byte for byte and lets visit replace the
// start tag of an element or drop the element. children, when set, is written
// at the end of the first element named parent.
func patchElements(raw []byte, visit func(element xml.StartElement, tag []byte) (replacement []byte, drop bool), parent string, children func(parentTag []byte) []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	var output bytes.Buffer
	copied, depth, parentDepth := 0, 0, 0
	var parentTag []byte

	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		end := int(decoder.InputOffset())

		switch element := token.(type) {
		case xml.StartElement:
			depth++
			tag := raw[start:end]

			if children != nil && parentTag == nil && element.Name.Local == parent {
				parentTag, parentDepth = tag, depth
				if isSelfClosing(tag) {
					output.Write(raw[copied:start])
					output.Write(openedTag(tag))
					output.Write(children(tag))
					fmt.Fprintf(&output, "</%s>", elementName(tag))
					copied, parentDepth = end, 0
				}

				continue
			}

			replacement, drop := visit(element, tag)
			switch {
			case drop:
				output.Write(raw[copied:start])
				if err := decoder.Skip(); err != nil {
					return nil, err
				}
				copied = int(decoder.InputOffset())
				depth--
			case replacement != nil:
				output.Write(raw[copied:start])
				output.Write(replacement)
				copied = end
			}
		case xml.EndElement:
			if depth == parentDepth {
				output.Write(raw[copied:start])
				output.Write(children(parentTag))
				copied, parentDepth = start, 0
			}
			depth--
		}
	}

	if children != nil && parentTag == nil {
		return nil, fmt.Errorf("no %s element", parent)
	}
	output.Write(raw[copied:])

	return output.Bytes(), nil
}

func (plan *savePlan) patchWorkbook(raw []byte) ([]byte, error) {
	highestSheetID := 0
	sheetElement, prefix := "sheet", "r"

	visit := func(element xml.StartElement, tag []byte) ([]byte, bool) {
		switch element.Name.Local {
		case "sheet":
			sheetElement = elementName(tag)
			if match := relationshipPrefix.FindSubmatch(tag); match != nil {
				prefix = string(match[1])
			}
			if number, err := strconv.Atoi(attribute(element, "sheetId")); err == nil {
				highestSheetID = max(highestSheetID, number)
			}

			relationshipID := ""
			for _, candidate := range element.Attr {
				if candidate.Name.Space == relationshipsNamespace && candidate.Name.Local == "id" {
					relationshipID = candidate.Value
				}
			}
			if _, deleted := plan.deleted[relationshipID]; deleted {
				return nil, true
			}
			if name, renamed := plan.renamed[relationshipID]; renamed {
				return setAttribute(tag, nameAttribute, "name", name), false
			}
		case "workbookView":
			// They count sheets, so they may point past the end once one is gone.
			if len(plan.deleted) > 0 {
				return firstSheetAttribute.ReplaceAll(activeTabAttribute.ReplaceAll(tag, nil), nil), false
			}
		case "calcPr":
			// A workbook without calculation settings is left as it is:
			// formulas saved without a result are recalculated anyway.
			if plan.recalculate {
				return setAttribute(tag, fullCalculationAttribute, "fullCalcOnLoad", "1"), false
			}
		}

		return nil, false
	}

	var children func(parentTag []byte) []byte
	if len(plan.added) > 0 {
		children = func(_ []byte) []byte {
			var elements bytes.Buffer
			for index, added := range plan.added {
				tag := fmt.Appendf(nil, `<%s sheetId="%d" %s:id="%s"/>`, sheetElement, highestSheetID+index+1, prefix, added.relationshipID)
				elements.Write(setAttribute(tag, nameAttribute, "name", added.sheet.Name))
			}

			return elements.Bytes()
		}
	}

	return patchElements(raw, visit, "sheets", children)
}

func (plan *savePlan) patchRelationships(raw []byte) ([]byte, error) {
	visit := func(element xml.StartElement, _ []byte) ([]byte, bool) {
		if element.Name.Local != "Relationship" {
			return nil, false
		}
		_, deleted := plan.deleted[attribute(element, "Id")]
		_, dropped := plan.droppedParts[resolveTarget(attribute(element, "Target"))]

		return nil, deleted || dropped
	}

	return patchElements(raw, visit, "Relationships", func(parentTag []byte) []byte {
		var elements bytes.Buffer
		for _, added := range plan.added {
			fmt.Fprintf(&elements, `<%sRelationship Id="%s" Type="%s" Target="%s"/>`,
				namePrefix(elementName(parentTag)), added.relationshipID, worksheetRelationshipType, strings.TrimPrefix(added.partName, "xl/"))
		}

		return elements.Bytes()
	})
}

func (plan *savePlan) patchContentTypes(raw []byte) ([]byte, error) {
	visit := func(element xml.StartElement, _ []byte) ([]byte, bool) {
		if element.Name.Local != "Override" {
			return nil, false
		}
		_, dropped := plan.droppedParts[strings.TrimPrefix(attribute(element, "PartName"), "/")]

		return nil, dropped
	}

	return patchElements(raw, visit, "Types", func(parentTag []byte) []byte {
		var elements bytes.Buffer
		for _, added := range plan.added {
			fmt.Fprintf(&elements, `<%sOverride PartName="/%s" ContentType="%s"/>`,
				namePrefix(elementName(parentTag)), added.partName, worksheetContentType)
		}

		return elements.Bytes()
	})
}

// sheetRewriter copies a sheet part byte for byte and changes only what
// differs from the sheet in memory: the position of rows and cells that moved,
// cells that were edited, added or removed, and formulas whose text or result
// no longer holds. The XML is never re-encoded, which keeps namespaces,
// attribute order and everything it does not understand intact.
//
// Inserting and deleting rows and columns never reorders what is left, so the
// file is still walked once, front to back.
type sheetRewriter struct {
	raw     []byte
	output  bytes.Buffer
	copied  int
	decoder *xml.Decoder
	prefix  string
	sheet   *Sheet
	// unshare: formulas stored once for a group of cells are written out per
	// cell, because the group no longer shares one text.
	unshare      bool
	movesColumns bool
	// Rows that hold cells the file does not have yet, ascending, and their columns.
	addedRows    []int
	addedColumns map[int][]int
}

func rewriteSheet(raw []byte, sheet *Sheet) ([]byte, error) {
	rewriter := &sheetRewriter{
		raw:          raw,
		decoder:      xml.NewDecoder(bytes.NewReader(raw)),
		sheet:        sheet,
		unshare:      len(sheet.operations) > 0,
		movesColumns: sheet.movesColumns(),
		addedColumns: make(map[int][]int),
	}
	for position := range sheet.changed {
		if _, exists := sheet.Cells[position]; exists {
			rewriter.addedColumns[position.Row] = append(rewriter.addedColumns[position.Row], position.Column)
		}
	}
	for row, columns := range rewriter.addedColumns {
		sort.Ints(columns)
		rewriter.addedRows = append(rewriter.addedRows, row)
	}
	sort.Ints(rewriter.addedRows)
	for position := range sheet.formulas {
		rewriter.unshare = rewriter.unshare || sheet.Cells[position].formulaChanged
	}

	depth, previousRow, foundData := 0, -1, false

	for {
		start := int(rewriter.decoder.InputOffset())
		token, err := rewriter.decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		end := int(rewriter.decoder.InputOffset())

		switch element := token.(type) {
		case xml.StartElement:
			depth++
			tag := raw[start:end]

			switch {
			case depth == 2 && element.Name.Local == "dimension" && isSelfClosing(tag) && sheet.RowCount > 0:
				last := Position{Row: sheet.RowCount - 1, Column: sheet.ColumnCount - 1}
				rewriter.replace(start, end, fmt.Appendf(nil, `<%s ref="A1:%s"/>`, elementName(tag), last.Reference()))
			case depth == 2 && element.Name.Local == "cols" && rewriter.movesColumns:
				if err := rewriter.rewriteColumns(start, tag); err != nil {
					return nil, err
				}
				depth--
			case depth == 2 && element.Name.Local == "mergeCells" && len(sheet.operations) > 0:
				if err := rewriter.decoder.Skip(); err != nil {
					return nil, err
				}
				rewriter.replace(start, int(rewriter.decoder.InputOffset()), rewriter.mergedAreas(elementName(tag)))
				depth--
			case depth == 2 && element.Name.Local == "sheetData":
				foundData = true
				rewriter.prefix = namePrefix(elementName(tag))
				if isSelfClosing(tag) && len(rewriter.addedRows) > 0 {
					rewriter.copyUntil(start)
					rewriter.output.Write(openedTag(tag))
					rewriter.writeAddedRowsBefore(maximumRows)
					fmt.Fprintf(&rewriter.output, "</%s>", elementName(tag))
					rewriter.skipTo(end)
				}
			case depth == 3 && element.Name.Local == "row":
				fileRow := previousRow + 1
				if number, err := strconv.Atoi(attribute(element, "r")); err == nil && number > 0 {
					fileRow = number - 1
				}
				previousRow = fileRow

				if err := rewriter.rewriteRow(element, start, end, fileRow); err != nil {
					return nil, err
				}
				depth--
			}
		case xml.EndElement:
			if depth == 2 && element.Name.Local == "sheetData" && start != end {
				rewriter.copyUntil(start)
				rewriter.writeAddedRowsBefore(maximumRows)
			}
			depth--
		}
	}

	if !foundData {
		return nil, errors.New("the sheet has no cell data section")
	}
	rewriter.copyUntil(len(raw))

	return rewriter.output.Bytes(), nil
}

func (rewriter *sheetRewriter) copyUntil(offset int) {
	if offset > rewriter.copied {
		rewriter.output.Write(rewriter.raw[rewriter.copied:offset])
		rewriter.copied = offset
	}
}

func (rewriter *sheetRewriter) skipTo(offset int) {
	rewriter.copied = offset
}

func (rewriter *sheetRewriter) replace(start int, end int, content []byte) {
	rewriter.copyUntil(start)
	rewriter.output.Write(content)
	rewriter.skipTo(end)
}

// skipElement drops the element whose start tag was just read.
func (rewriter *sheetRewriter) skipElement(start int) error {
	if err := rewriter.decoder.Skip(); err != nil {
		return err
	}
	rewriter.replace(start, int(rewriter.decoder.InputOffset()), nil)

	return nil
}

func (rewriter *sheetRewriter) mergedAreas(name string) []byte {
	merges := rewriter.sheet.Merges
	if len(merges) == 0 {
		return nil
	}

	var areas bytes.Buffer
	fmt.Fprintf(&areas, `<%s count="%d">`, name, len(merges))
	for _, merge := range merges {
		fmt.Fprintf(&areas, `<%smergeCell ref="%s:%s"/>`, namePrefix(name), merge.First.Reference(), merge.Last.Reference())
	}
	fmt.Fprintf(&areas, "</%s>", name)

	return areas.Bytes()
}

// rewriteColumns moves the column settings along with the columns. The whole
// element goes when no setting is left, because it may not be empty.
func (rewriter *sheetRewriter) rewriteColumns(start int, tag []byte) error {
	var kept bytes.Buffer

	for {
		childStart := int(rewriter.decoder.InputOffset())
		token, err := rewriter.decoder.Token()
		if err != nil {
			return err
		}

		if _, isEnd := token.(xml.EndElement); isEnd {
			break
		}
		element, isStart := token.(xml.StartElement)
		if !isStart {
			continue
		}

		childTag := rewriter.raw[childStart:int(rewriter.decoder.InputOffset())]
		if err := rewriter.decoder.Skip(); err != nil {
			return err
		}
		child := rewriter.raw[childStart:int(rewriter.decoder.InputOffset())]

		minimum, minimumError := strconv.Atoi(attribute(element, "min"))
		maximum, maximumError := strconv.Atoi(attribute(element, "max"))
		if element.Name.Local != "col" || minimumError != nil || maximumError != nil {
			kept.Write(child)

			continue
		}

		first, last, valid := rewriter.sheet.mapSpan(minimum-1, min(maximum, maximumColumns)-1, false)
		if !valid {
			continue
		}
		moved := setAttribute(childTag, minimumAttribute, "min", strconv.Itoa(first+1))
		kept.Write(setAttribute(moved, maximumAttribute, "max", strconv.Itoa(last+1)))
		kept.Write(child[len(childTag):])
	}

	content := []byte(nil)
	if kept.Len() > 0 {
		content = slices.Concat(openedTag(tag), kept.Bytes(), fmt.Appendf(nil, "</%s>", elementName(tag)))
	}
	rewriter.replace(start, int(rewriter.decoder.InputOffset()), content)

	return nil
}

// takeAdded returns the columns of the cells to add to a row, once.
func (rewriter *sheetRewriter) takeAdded(row int) []int {
	if len(rewriter.addedRows) == 0 || rewriter.addedRows[0] != row {
		return nil
	}
	rewriter.addedRows = rewriter.addedRows[1:]

	return rewriter.addedColumns[row]
}

// writeAddedRowsBefore adds the rows that hold cells but are not in the file yet.
func (rewriter *sheetRewriter) writeAddedRowsBefore(row int) {
	for len(rewriter.addedRows) > 0 && rewriter.addedRows[0] < row {
		addedRow := rewriter.addedRows[0]

		var cells bytes.Buffer
		for _, column := range rewriter.takeAdded(addedRow) {
			rewriter.writeCell(&cells, Position{Row: addedRow, Column: column})
		}
		if cells.Len() > 0 {
			fmt.Fprintf(&rewriter.output, `<%srow r="%d">%s</%srow>`, rewriter.prefix, addedRow+1, cells.Bytes(), rewriter.prefix)
		}
	}
}

// rewriteRow consumes one row element, start tag already read. fileRow is
// where the file has it; the sheet may have moved or deleted it since.
func (rewriter *sheetRewriter) rewriteRow(element xml.StartElement, tagStart int, tagEnd int, fileRow int) error {
	row, _, kept := rewriter.sheet.mapSpan(fileRow, fileRow, true)
	rewriter.copyUntil(tagStart)
	if !kept {
		return rewriter.skipElement(tagStart)
	}
	rewriter.writeAddedRowsBefore(row)

	added := rewriter.takeAdded(row)
	tag := rewriter.raw[tagStart:tagEnd]
	rowTag := tag
	if attribute(element, "r") != strconv.Itoa(row+1) {
		rowTag = setAttribute(rowTag, referenceAttribute, "r", strconv.Itoa(row+1))
	}
	// The spans attribute is a hint about the row's width that added or moved cells may contradict.
	if len(added) > 0 || rewriter.movesColumns {
		rowTag = spansAttribute.ReplaceAll(rowTag, nil)
	}

	writeAdded := func(before int) {
		for len(added) > 0 && added[0] < before {
			rewriter.writeCell(&rewriter.output, Position{Row: row, Column: added[0]})
			added = added[1:]
		}
	}

	if isSelfClosing(tag) {
		if _, err := rewriter.decoder.Token(); err != nil {
			return err
		}
		if len(added) > 0 {
			rewriter.replace(tagStart, tagEnd, openedTag(rowTag))
			writeAdded(maximumColumns)
			fmt.Fprintf(&rewriter.output, "</%s>", elementName(tag))
		} else if !bytes.Equal(rowTag, tag) {
			rewriter.replace(tagStart, tagEnd, rowTag)
		}

		return nil
	}
	if !bytes.Equal(rowTag, tag) {
		rewriter.replace(tagStart, tagEnd, rowTag)
	}

	previousColumn := -1
	for {
		start := int(rewriter.decoder.InputOffset())
		token, err := rewriter.decoder.Token()
		if err != nil {
			return err
		}

		switch cellElement := token.(type) {
		case xml.EndElement:
			rewriter.copyUntil(start)
			writeAdded(maximumColumns)

			return nil
		case xml.StartElement:
			if cellElement.Name.Local != "c" {
				if err := rewriter.decoder.Skip(); err != nil {
					return err
				}

				continue
			}

			fileColumn := previousColumn + 1
			if position, valid := ParsePosition(attribute(cellElement, "r")); valid {
				fileColumn = position.Column
			}
			previousColumn = fileColumn

			span, err := rewriter.scanCell(start)
			if err != nil {
				return err
			}

			filePosition := Position{Row: fileRow, Column: fileColumn}
			column, _, columnKept := rewriter.sheet.mapSpan(fileColumn, fileColumn, false)
			position := Position{Row: row, Column: column}
			_, edited := rewriter.sheet.removed[filePosition]
			cell, loaded := rewriter.sheet.Cells[position]
			isSameCell := loaded && cell.fromFile && cell.source == filePosition

			rewriter.copyUntil(start)
			// A cell of the file that is not the one in memory was replaced,
			// unless it was never loaded: then it stays, wherever it moved to.
			if !columnKept || edited || (loaded && !isSameCell) {
				rewriter.skipTo(span.end)

				continue
			}
			writeAdded(column)
			rewriter.keepCell(span, cellElement, position, cell, isSameCell)
		}
	}
}

// cellSpan is where a cell element and the parts a save may replace sit in the
// file. The formula and value offsets are zero when the cell has none.
type cellSpan struct {
	start        int
	tagEnd       int
	end          int
	formulaStart int
	formulaEnd   int
	valueStart   int
	valueEnd     int
	formulaName  string
}

// scanCell consumes a cell element, start tag already read.
func (rewriter *sheetRewriter) scanCell(cellStart int) (cellSpan, error) {
	span := cellSpan{start: cellStart, tagEnd: int(rewriter.decoder.InputOffset())}

	for {
		start := int(rewriter.decoder.InputOffset())
		token, err := rewriter.decoder.Token()
		if err != nil {
			return cellSpan{}, err
		}

		switch element := token.(type) {
		case xml.StartElement:
			tagEnd := int(rewriter.decoder.InputOffset())
			if err := rewriter.decoder.Skip(); err != nil {
				return cellSpan{}, err
			}
			end := int(rewriter.decoder.InputOffset())

			switch element.Name.Local {
			case "v":
				span.valueStart, span.valueEnd = start, end
			case "f":
				span.formulaStart, span.formulaEnd = start, end
				span.formulaName = elementName(rewriter.raw[start:tagEnd])
			}
		case xml.EndElement:
			span.end = int(rewriter.decoder.InputOffset())

			return span, nil
		}
	}
}

// keepCell writes a cell of the file at its position, changing only its
// reference, a formula whose text changed and a result that no longer holds.
func (rewriter *sheetRewriter) keepCell(span cellSpan, element xml.StartElement, position Position, cell Cell, loaded bool) {
	type replacement struct {
		start   int
		end     int
		content []byte
	}
	var replacements []replacement

	if attribute(element, "r") != position.Reference() {
		tag := setAttribute(rewriter.raw[span.start:span.tagEnd], referenceAttribute, "r", position.Reference())
		replacements = append(replacements, replacement{start: span.start, end: span.tagEnd, content: tag})
	}
	if loaded && span.formulaEnd > 0 && cell.Formula != "" && (cell.formulaChanged || (cell.sharedFormula && rewriter.unshare)) {
		var formula bytes.Buffer
		fmt.Fprintf(&formula, "<%s>", span.formulaName)
		_ = xml.EscapeText(&formula, []byte(cell.Formula))
		fmt.Fprintf(&formula, "</%s>", span.formulaName)
		replacements = append(replacements, replacement{start: span.formulaStart, end: span.formulaEnd, content: formula.Bytes()})
	}
	// Dropping the stored result keeps every application from showing an
	// outdated number: it recalculates a formula that has none.
	if loaded && span.valueEnd > 0 && cell.Stale && !cell.Uncalculated {
		replacements = append(replacements, replacement{start: span.valueStart, end: span.valueEnd})
	}

	sort.Slice(replacements, func(first int, second int) bool { return replacements[first].start < replacements[second].start })
	for _, part := range replacements {
		rewriter.replace(part.start, part.end, part.content)
	}
}

func (rewriter *sheetRewriter) writeCell(output *bytes.Buffer, position Position) {
	cell := rewriter.sheet.Cells[position]

	prefix := rewriter.prefix
	format := ""
	if cell.FormatID != 0 {
		format = fmt.Sprintf(` s="%d"`, cell.FormatID)
	}
	opening := fmt.Sprintf(`<%sc r="%s"%s`, prefix, position.Reference(), format)

	switch {
	case cell.Display == "":
		if format != "" {
			output.WriteString(opening + "/>")
		}
	case cell.Kind == KindNumber || cell.Kind == KindDate:
		fmt.Fprintf(output, `%s><%sv>%s</%sv></%sc>`, opening, prefix, strconv.FormatFloat(cell.Number, 'g', -1, 64), prefix, prefix)
	case cell.Kind == KindBoolean:
		stored := "0"
		if cell.Display == "TRUE" {
			stored = "1"
		}
		fmt.Fprintf(output, `%s t="b"><%sv>%s</%sv></%sc>`, opening, prefix, stored, prefix, prefix)
	default:
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(encodeEscapes(cell.Display)))
		fmt.Fprintf(output, `%s t="inlineStr"><%sis><%st xml:space="preserve">%s</%st></%sis></%sc>`, opening, prefix, prefix, escaped.Bytes(), prefix, prefix, prefix)
	}
}

// encodeEscapes protects text that happens to look like an _xHHHH_ escape, so
// it reads back as typed.
func encodeEscapes(text string) string {
	if !strings.Contains(text, "_x") {
		return text
	}

	var encoded strings.Builder
	for offset := 0; offset < len(text); offset++ {
		if text[offset] == '_' && decodeEscapes(text[offset:min(offset+escapeLength, len(text))]) != text[offset:min(offset+escapeLength, len(text))] {
			encoded.WriteString("_x005F_")

			continue
		}
		encoded.WriteByte(text[offset])
	}

	return encoded.String()
}

func isSelfClosing(tag []byte) bool {
	return bytes.HasSuffix(tag, []byte("/>"))
}

// openedTag turns <row .../> into <row ...> so children can follow.
func openedTag(tag []byte) []byte {
	if !isSelfClosing(tag) {
		return tag
	}

	return append(bytes.TrimRight(tag[:len(tag)-2], " \t\r\n"), '>')
}

// elementName is the name as written in the tag, prefix included.
func elementName(tag []byte) string {
	name := tag[1:]
	if end := bytes.IndexAny(name, " \t\r\n/>"); end >= 0 {
		name = name[:end]
	}

	return string(name)
}

func namePrefix(name string) string {
	if separator := strings.IndexByte(name, ':'); separator >= 0 {
		return name[:separator+1]
	}

	return ""
}

func attribute(element xml.StartElement, name string) string {
	for _, candidate := range element.Attr {
		if candidate.Name.Local == name {
			return candidate.Value
		}
	}

	return ""
}
