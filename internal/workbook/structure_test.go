package workbook_test

import (
	"archive/zip"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

const (
	wideSheet  = 2
	rulesSheet = 3

	summaryPart = "xl/worksheets/sheet2.xml"
)

func restructure(test *testing.T, book *workbook.Workbook, sheetIndex int, kind workbook.StructureKind, index int, count int) workbook.StructureChange {
	test.Helper()

	change, err := book.Restructure(sheetIndex, kind, index, count)
	if err != nil {
		test.Fatalf("restructure: %v", err)
	}
	book.RefreshStale()

	return change
}

func save(test *testing.T, book *workbook.Workbook) {
	test.Helper()

	if err := book.Save(); err != nil {
		test.Fatalf("save: %v", err)
	}
}

func formulaAt(test *testing.T, sheet *workbook.Sheet, reference string) string {
	test.Helper()

	return cellAt(test, sheet, reference).Formula
}

func sheetNames(book *workbook.Workbook) string {
	var names []string
	for _, sheet := range book.Sheets {
		names = append(names, sheet.Name)
	}

	return strings.Join(names, ",")
}

// rewriteParts copies the file with some parts changed, to build workbooks the sample does not cover.
func rewriteParts(test *testing.T, filePath string, rewrite func(name string, content string) string) {
	test.Helper()

	parts := readParts(test, filePath)
	file, err := os.Create(filePath)
	if err != nil {
		test.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for name, content := range parts {
		writer, err := archive.Create(name)
		if err != nil {
			test.Fatal(err)
		}
		if _, err := writer.Write([]byte(rewrite(name, content))); err != nil {
			test.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), file.Close()); err != nil {
		test.Fatal(err)
	}
}

func TestInsertingRowsMovesCellsAndTheFormulasThatReadThem(test *testing.T) {
	book, filePath := openSampleFile(test)

	restructure(test, book, summarySheet, workbook.InsertRows, 1, 2)
	summary := book.Sheets[summarySheet]

	if got := cellAt(test, summary, "A5").Display; got != "Revenue" {
		test.Errorf("A5 = %q, want the row that was at 3", got)
	}
	for reference, want := range map[string]string{"B15": "B5+B6", "B16": "B15*2", "B17": "SUM(Orders!D2:D61)", "B22": "A22*2", "B24": "A24*2"} {
		if got := formulaAt(test, summary, reference); got != want {
			test.Errorf("%s = %q, want %q", reference, got, want)
		}
	}
	if stale := staleCells(test, book, "B15", "B16", "B24"); stale != "" {
		test.Errorf("stale = %s: the results still hold after an insert", stale)
	}
	if merge, merged := summary.MergeAt(workbook.Position{}); !merged || merge.Last.Column != 3 {
		test.Error("the merged title above the insert must stay")
	}
	if !book.Dirty() {
		test.Error("the workbook must be dirty")
	}

	save(test, book)
	saved := reopen(test, filePath)
	if got := formulaAt(test, saved.Sheets[summarySheet], "B24"); got != "A24*2" {
		test.Errorf("saved B24 = %q", got)
	}
	if got := cellAt(test, saved.Sheets[summarySheet], "B15").Display; got != "1,230,047" {
		test.Errorf("saved B15 = %q, want the result kept", got)
	}

	parts := readParts(test, filePath)
	sheetPart := parts[summaryPart]
	for _, want := range []string{
		`<c r="B22"><f>A22*2</f><v>20</v></c>`,
		`<c r="B24"><f>A24*2</f><v>60</v></c>`,
		`<row r="26" spans="1:2"/>`,
		`<c r="A28" s="`,
		`<mergeCell ref="A1:D1"/>`,
	} {
		if !strings.Contains(sheetPart, want) {
			test.Errorf("sheet part lacks %s", want)
		}
	}
	if strings.Contains(sheetPart, "shared") {
		test.Error("formulas stored once for a group must be written out per cell once rows moved")
	}
	if _, kept := parts["xl/calcChain.xml"]; kept || strings.Contains(parts["xl/_rels/workbook.xml.rels"], "calcChain") || strings.Contains(parts["[Content_Types].xml"], "calcChain") {
		test.Error("the calculation chain names cells that moved and must go")
	}
	if !strings.Contains(parts["xl/workbook.xml"], `fullCalcOnLoad="1"`) {
		test.Error("the workbook must ask for a recalculation")
	}

}

func TestUndoingARestructureLeavesNothingChanged(test *testing.T) {
	book, _ := openSampleFile(test)

	edit(test, book, summarySheet, "B3", "")
	inserted := restructure(test, book, summarySheet, workbook.InsertRows, 0, 1)
	if stale := staleCells(test, book, "B14", "B15"); stale != "B14,B15" {
		test.Errorf("stale = %q: a blanked cell keeps its readers stale when rows move", stale)
	}
	deleted := restructure(test, book, summarySheet, workbook.DeleteColumns, 1, 1)
	if _, exists := book.Sheets[summarySheet].Cells[workbook.Position{Row: 14, Column: 1}]; exists {
		test.Error("column B must be gone")
	}

	book.UndoRestructure(deleted)
	book.UndoRestructure(inserted)
	book.RefreshStale()

	summary := book.Sheets[summarySheet]
	if got := formulaAt(test, summary, "B13"); got != "B3+B4" {
		test.Errorf("B13 = %q", got)
	}
	if got := formulaAt(test, summary, "B22"); got != "A22*2" {
		test.Errorf("B22 = %q", got)
	}
	if stale := staleCells(test, book, "B13", "B14", "B17"); stale != "B13,B14" {
		test.Errorf("stale = %q", stale)
	}
	if merge, _ := summary.MergeAt(workbook.Position{}); merge.Last.Column != 3 {
		test.Errorf("merge = %v", merge)
	}
}

func TestDeletingRowsBreaksAndShrinksReferences(test *testing.T) {
	book, filePath := openSampleFile(test)

	restructure(test, book, summarySheet, workbook.DeleteRows, 3, 1)
	restructure(test, book, ordersSheet, workbook.DeleteRows, 1, 2)
	summary := book.Sheets[summarySheet]

	for reference, want := range map[string]string{"B12": "B3+#REF!", "B13": "B12*2", "B14": "SUM(Orders!D2:D59)"} {
		if got := formulaAt(test, summary, reference); got != want {
			test.Errorf("%s = %q, want %q", reference, got, want)
		}
	}
	if stale := staleCells(test, book, "B12", "B13", "B14", "B16"); stale != "B12,B13,B14" {
		test.Errorf("stale = %q", stale)
	}
	if got := cellAt(test, book.Sheets[ordersSheet], "A2").Display; got != "1003" {
		test.Errorf("Orders A2 = %q", got)
	}

	save(test, book)
	saved := reopen(test, filePath)
	if got := cellAt(test, saved.Sheets[ordersSheet], "A2").Display; got != "1003" {
		test.Errorf("saved Orders A2 = %q", got)
	}
	if cell := cellAt(test, saved.Sheets[summarySheet], "B14"); !cell.Uncalculated || cell.Formula != "SUM(Orders!D2:D59)" {
		test.Errorf("saved B14 = %+v, want the outdated result dropped", cell)
	}
	if hidden := readParts(test, filePath)["xl/worksheets/sheet3.xml"]; !strings.Contains(hidden, "<f>Orders!#REF!</f></c>") {
		test.Errorf("the hidden sheet's formula must follow the deletion: %s", hidden)
	}
	if book.Dirty() {
		test.Error("nothing is left to save")
	}
}

func TestInsertingAndDeletingColumns(test *testing.T) {
	book, filePath := openSampleFile(test)

	restructure(test, book, ordersSheet, workbook.InsertColumns, 1, 1)
	restructure(test, book, summarySheet, workbook.DeleteColumns, 3, 1)
	edit(test, book, ordersSheet, "B2", "new")

	if got := cellAt(test, book.Sheets[ordersSheet], "C1").Display; got != "Customer" {
		test.Errorf("Orders C1 = %q", got)
	}
	if got := formulaAt(test, book.Sheets[summarySheet], "B15"); got != "SUM(Orders!E2:E61)" {
		test.Errorf("B15 = %q", got)
	}

	save(test, book)
	saved := reopen(test, filePath)
	orders, summary := saved.Sheets[ordersSheet], saved.Sheets[summarySheet]

	if got := cellAt(test, orders, "B2").Display; got != "new" {
		test.Errorf("saved B2 = %q", got)
	}
	if got := cellAt(test, orders, "E2").Display; got != "€ 149.50" {
		test.Errorf("saved E2 = %q", got)
	}
	if orders.ColumnWidths[2] != 20 || orders.ColumnWidths[4] != 14 {
		test.Errorf("widths = %v, want them moved with their columns", orders.ColumnWidths)
	}
	if merge, _ := summary.MergeAt(workbook.Position{}); merge.Last.Column != 2 {
		test.Errorf("merge = %v, want it one column narrower", merge)
	}
	if strings.Contains(readParts(test, filePath)[summaryPart], "spans=") {
		test.Error("row width hints must go when columns move")
	}
}

func TestStructureIsRefusedWhereGogoSheetsCannotMoveEverything(test *testing.T) {
	book, filePath := openSampleFile(test)

	if _, err := book.Restructure(rulesSheet, workbook.DeleteRows, 0, 1); !errors.Is(err, workbook.ErrStructureBlocked) || !strings.Contains(err.Error(), "conditional formatting") {
		test.Errorf("err = %v", err)
	}
	if book.Dirty() {
		test.Error("a refused change must leave nothing behind")
	}

	rewriteParts(test, filePath, func(name string, content string) string {
		if name != "xl/workbook.xml" {
			return content
		}

		return strings.Replace(content, "<calcPr", `<definedNames><definedName name="Total">Summary!$B$13</definedName></definedNames><calcPr`, 1)
	})
	named := reopen(test, filePath)

	if _, err := named.Restructure(ordersSheet, workbook.InsertRows, 0, 1); !errors.Is(err, workbook.ErrStructureBlocked) || !strings.Contains(err.Error(), "named ranges") {
		test.Errorf("err = %v", err)
	}
	if _, err := named.RenameSheet(ordersSheet, "Other"); !errors.Is(err, workbook.ErrStructureBlocked) {
		test.Errorf("rename err = %v", err)
	}
	if _, err := named.DeleteSheet(wideSheet); !errors.Is(err, workbook.ErrStructureBlocked) {
		test.Errorf("delete err = %v", err)
	}

	added := named.AddSheet()
	if _, err := named.RenameSheet(added.Index, "Notes"); err != nil {
		test.Errorf("a new sheet is in no name yet: %v", err)
	}
	save(test, named)
	if got := sheetNames(reopen(test, filePath)); got != "Orders,Summary,Wide,Rules,Notes" {
		test.Errorf("sheets = %s", got)
	}
}

func TestAddingRenamingAndDeletingSheets(test *testing.T) {
	book, filePath := openSampleFile(test)

	added := book.AddSheet()
	edit(test, book, added.Index, "B2", "42")
	if _, err := book.RenameSheet(ordersSheet, "Order list"); err != nil {
		test.Fatal(err)
	}
	if _, err := book.DeleteSheet(wideSheet); err != nil {
		test.Fatal(err)
	}
	book.RefreshStale()

	if got := formulaAt(test, book.Sheets[summarySheet], "B15"); got != "SUM('Order list'!D2:D61)" {
		test.Errorf("B15 = %q", got)
	}
	if stale := staleCells(test, book, "B15"); stale != "" {
		test.Error("a rename changes no result")
	}

	save(test, book)
	saved := reopen(test, filePath)

	if got := sheetNames(saved); got != "Order list,Summary,Rules,Sheet1" {
		test.Fatalf("sheets = %s", got)
	}
	if got := cellAt(test, saved.Sheets[3], "B2").Display; got != "42" {
		test.Errorf("new sheet B2 = %q", got)
	}
	if got := cellAt(test, saved.Sheets[summarySheet], "B15").Display; got != "€ 510,072.50" {
		test.Errorf("B15 = %q, want the result kept through a rename", got)
	}

	parts := readParts(test, filePath)
	if _, kept := parts["xl/worksheets/sheet4.xml"]; kept || strings.Contains(parts["[Content_Types].xml"], "sheet4.xml") || strings.Contains(parts["xl/_rels/workbook.xml.rels"], "sheet4.xml") {
		test.Error("the deleted sheet must leave the file")
	}
	if !strings.Contains(parts["xl/workbook.xml"], `<sheet name="Archive" sheetId="3" state="hidden" r:id="rId3"/>`) {
		test.Error("the hidden sheet must stay as it is")
	}
	if !strings.Contains(parts["xl/workbook.xml"], `<sheet sheetId="6" r:id="rId10" name="Sheet1"/>`) {
		test.Errorf("workbook part = %s", parts["xl/workbook.xml"])
	}

	// A second round works on the file as saved.
	if _, err := saved.DeleteSheet(3); err != nil {
		test.Fatal(err)
	}
	save(test, saved)
	if got := sheetNames(reopen(test, filePath)); got != "Order list,Summary,Rules" {
		test.Errorf("sheets = %s", got)
	}
}

func TestDeletingASheetBreaksTheFormulasThatReadIt(test *testing.T) {
	book, _ := openSampleFile(test)

	change, err := book.DeleteSheet(ordersSheet)
	if err != nil {
		test.Fatal(err)
	}
	book.RefreshStale()

	summary := book.Sheets[0]
	if got := formulaAt(test, summary, "B15"); got != "SUM(#REF!)" {
		test.Errorf("B15 = %q", got)
	}
	if !cellAt(test, summary, "B15").Stale {
		test.Error("B15 must be stale")
	}

	book.RestoreSheetChange(change, false)
	book.RefreshStale()
	if got := formulaAt(test, book.Sheets[summarySheet], "B15"); got != "SUM(Orders!D2:D61)" || book.Dirty() {
		test.Errorf("after undo B15 = %q, dirty = %v", got, book.Dirty())
	}
}

func TestSheetNamesAreChecked(test *testing.T) {
	book, _ := openSampleFile(test)

	for _, name := range []string{"", "   ", "a/b", "a[1]", "'quoted'", strings.Repeat("x", 32), "tab\there"} {
		if _, err := book.RenameSheet(wideSheet, name); !errors.Is(err, workbook.ErrSheetName) {
			test.Errorf("%q: err = %v", name, err)
		}
	}
	if _, err := book.RenameSheet(wideSheet, "summary"); !errors.Is(err, workbook.ErrSheetNameTaken) {
		test.Errorf("err = %v", err)
	}
	if _, err := book.RenameSheet(wideSheet, "ARCHIVE"); !errors.Is(err, workbook.ErrSheetNameTaken) {
		test.Errorf("a hidden sheet's name is taken too: %v", err)
	}

	for len(book.Sheets) > 1 {
		if _, err := book.DeleteSheet(0); err != nil {
			test.Fatal(err)
		}
	}
	if _, err := book.DeleteSheet(0); !errors.Is(err, workbook.ErrLastSheet) {
		test.Errorf("err = %v", err)
	}
}
