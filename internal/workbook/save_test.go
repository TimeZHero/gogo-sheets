package workbook_test

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TimeZHero/gogo-sheets/internal/sample"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

const (
	ordersSheet  = 0
	summarySheet = 1
)

func openSampleFile(test *testing.T) (*workbook.Workbook, string) {
	test.Helper()

	filePath := filepath.Join(test.TempDir(), "sample.xlsx")
	file, err := os.Create(filePath)
	if err != nil {
		test.Fatal(err)
	}
	if err := sample.Write(file); err != nil {
		test.Fatal(err)
	}
	if err := file.Close(); err != nil {
		test.Fatal(err)
	}

	return reopen(test, filePath), filePath
}

func reopen(test *testing.T, filePath string) *workbook.Workbook {
	test.Helper()

	book, err := workbook.Open(filePath)
	if err != nil {
		test.Fatal(err)
	}

	return book
}

func edit(test *testing.T, book *workbook.Workbook, sheetIndex int, reference string, input string) workbook.Change {
	test.Helper()

	position, valid := workbook.ParsePosition(reference)
	if !valid {
		test.Fatalf("invalid reference %q", reference)
	}
	change, err := book.Edit(sheetIndex, position, input)
	if err != nil {
		test.Fatalf("edit %s: %v", reference, err)
	}
	book.RefreshStale()

	return change
}

func readParts(test *testing.T, filePath string) map[string]string {
	test.Helper()

	archive, err := zip.OpenReader(filePath)
	if err != nil {
		test.Fatal(err)
	}
	defer archive.Close()

	parts := make(map[string]string)
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			test.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			test.Fatal(err)
		}
		parts[file.Name] = string(content)
	}

	return parts
}

func TestEditKeepsTheNumberFormatOfTheCell(test *testing.T) {
	book, _ := openSampleFile(test)
	orders := book.Sheets[ordersSheet]

	cases := []struct {
		reference string
		input     string
		display   string
		raw       string
		kind      workbook.Kind
	}{
		{"E3", "0.5", "50.00%", "0.5", workbook.KindNumber},
		{"E4", "12%", "12.00%", "0.12", workbook.KindNumber},
		{"D2", "1000", "€ 1,000.00", "1000", workbook.KindNumber},
		{"C2", "46100", "3/19/2026", "3/19/2026", workbook.KindDate},
		{"A2", "hello", "hello", "hello", workbook.KindText},
		{"A3", "'123", "123", "123", workbook.KindText},
		{"A4", " 42 ", "42", "42", workbook.KindNumber},
		{"A5", "true", "TRUE", "TRUE", workbook.KindBoolean},
		{"A6", "=A1+1", "=A1+1", "=A1+1", workbook.KindText},
		{"A7", "1e3", "1000", "1000", workbook.KindNumber},
		{"A8", "0x10", "0x10", "0x10", workbook.KindText},
		{"A9", "a\x1b[31m\tb", "a [31m b", "a [31m b", workbook.KindText},
	}

	for _, testCase := range cases {
		edit(test, book, ordersSheet, testCase.reference, testCase.input)
		cell := cellAt(test, orders, testCase.reference)
		if cell.Display != testCase.display || cell.Raw != testCase.raw || cell.Kind != testCase.kind || cell.HasFormula {
			test.Errorf("%s ← %q: display %q raw %q kind %d", testCase.reference, testCase.input, cell.Display, cell.Raw, cell.Kind)
		}
	}
}

func TestClearingRemovesTheValueAndKeepsTheFormat(test *testing.T) {
	book, _ := openSampleFile(test)
	orders := book.Sheets[ordersSheet]

	edit(test, book, ordersSheet, "A1", "")
	if header := cellAt(test, orders, "A1"); header.Display != "" || header.Style == nil || header.Style.FillColor == nil {
		test.Errorf("a cleared styled cell keeps its style: %+v", header)
	}

	edit(test, book, ordersSheet, "B2", "")
	position, _ := workbook.ParsePosition("B2")
	if _, exists := orders.Cells[position]; exists {
		test.Error("a cleared plain cell is gone")
	}
}

func TestFormulaCellsCannotBeEdited(test *testing.T) {
	book, _ := openSampleFile(test)
	position, _ := workbook.ParsePosition("B13")

	if _, err := book.Edit(summarySheet, position, "5"); !errors.Is(err, workbook.ErrFormulaCell) {
		test.Errorf("err = %v", err)
	}
	if book.Dirty() {
		test.Error("a refused edit changes nothing")
	}
}

func staleCells(test *testing.T, book *workbook.Workbook, references ...string) string {
	test.Helper()

	var stale []string
	for _, reference := range references {
		if cellAt(test, book.Sheets[summarySheet], reference).Stale {
			stale = append(stale, reference)
		}
	}

	return strings.Join(stale, ",")
}

func TestEditsMarkTheFormulasThatReadThemAsStale(test *testing.T) {
	book, _ := openSampleFile(test)
	formulas := []string{"B13", "B14", "B15", "B16", "B17", "B18", "B20", "B21", "B22"}

	if got := staleCells(test, book, formulas...); got != "B18" {
		test.Fatalf("stale after opening = %s, want only the uncalculated formula", got)
	}
	if display := cellAt(test, book.Sheets[summarySheet], "B18").Display; display != "=B9*2" {
		test.Errorf("an uncalculated formula shows its text, got %q", display)
	}

	change := edit(test, book, summarySheet, "B3", "5")
	if got := staleCells(test, book, formulas...); got != "B13,B14,B16,B18" {
		test.Errorf("stale after editing B3 = %s", got)
	}

	book.Restore(change, false)
	book.RefreshStale()
	if got := staleCells(test, book, formulas...); got != "B18" || book.Dirty() {
		test.Errorf("stale after undo = %s, dirty = %v", got, book.Dirty())
	}

	edit(test, book, summarySheet, "A21", "25")
	if got := staleCells(test, book, formulas...); got != "B16,B18,B21" {
		test.Errorf("stale after editing A21 = %s, want only the shared formula of that row", got)
	}

	edit(test, book, ordersSheet, "D5", "1")
	if got := staleCells(test, book, "B15"); got != "B15" {
		test.Error("a formula that reads another sheet goes stale too")
	}
}

func TestSaveWritesOnlyTheEditedCells(test *testing.T) {
	book, filePath := openSampleFile(test)
	before := readParts(test, filePath)

	edit(test, book, ordersSheet, "E3", "0.5")
	edit(test, book, ordersSheet, "B2", `Edited & <co> "quoted"`)
	edit(test, book, ordersSheet, "H2", "")
	edit(test, book, ordersSheet, "K5", "beyond the last column")
	edit(test, book, ordersSheet, "A6", "_x0041_ stays as typed")
	edit(test, book, summarySheet, "A2", "inserted between rows")
	edit(test, book, summarySheet, "A24", "into an empty row")
	edit(test, book, summarySheet, "C25", "7")
	edit(test, book, summarySheet, "A40", "after the last row")
	edit(test, book, summarySheet, "B5", "0.5")

	if !book.Dirty() {
		test.Fatal("edits make the workbook dirty")
	}
	if err := book.Save(); err != nil {
		test.Fatal(err)
	}
	if book.Dirty() {
		test.Error("a saved workbook is clean")
	}

	saved := reopen(test, filePath)
	orders, summary := saved.Sheets[ordersSheet], saved.Sheets[summarySheet]
	expected := []struct {
		sheet     *workbook.Sheet
		reference string
		display   string
	}{
		{orders, "E3", "50.00%"},
		{orders, "B2", `Edited & <co> "quoted"`},
		{orders, "H2", ""},
		{orders, "K5", "beyond the last column"},
		{orders, "A6", "_x0041_ stays as typed"},
		{orders, "B3", "Blue Harbor"},
		{orders, "I5", cellAt(test, book.Sheets[ordersSheet], "I5").Display},
		{summary, "A2", "inserted between rows"},
		{summary, "A24", "into an empty row"},
		{summary, "A25", "1"},
		{summary, "B25", "2"},
		{summary, "C25", "7"},
		{summary, "A40", "after the last row"},
		{summary, "B5", "50.00%"},
		{summary, "A1", "Quarterly summary"},
		{summary, "B17", "9"},
	}
	for _, check := range expected {
		if display := cellAt(test, check.sheet, check.reference).Display; display != check.display {
			test.Errorf("%s!%s = %q, want %q", check.sheet.Name, check.reference, display, check.display)
		}
	}
	if !cellAt(test, orders, "A1").Style.Bold {
		test.Error("styles survive a save")
	}
	if orders.ColumnCount != 11 || summary.RowCount != 40 {
		test.Errorf("extents = %d columns, %d rows", orders.ColumnCount, summary.RowCount)
	}

	after := readParts(test, filePath)
	if len(after) != len(before) {
		test.Errorf("parts = %d, want %d", len(after), len(before))
	}
	for name, content := range before {
		edited := name == "xl/worksheets/sheet1.xml" || name == "xl/worksheets/sheet2.xml" || name == "xl/workbook.xml"
		if !edited && after[name] != content {
			test.Errorf("%s changed although nothing in it was edited", name)
		}
	}

	summaryXML := after["xl/worksheets/sheet2.xml"]
	for _, fragment := range []string{
		`<row r="1">`,
		`</row><row r="2"><c r="A2" t="inlineStr">`,
		`<row r="24"><c r="A24" t="inlineStr"><is><t xml:space="preserve">into an empty row</t></is></c></row>`,
		`<row r="25"><c r="A25"><v>1</v></c><c r="B25"><v>2</v></c><c r="C25"><v>7</v></c></row>`,
		`<row r="40"><c r="A40" t="inlineStr">`,
		`<c r="B5" s="4"><v>0.5</v></c>`,
		`<c r="B17" s="0"><f>B6*24</f><v>9</v></c>`,
		`<mergeCell ref="A1:D1"/>`,
	} {
		if !strings.Contains(summaryXML, fragment) {
			test.Errorf("saved sheet lacks %s", fragment)
		}
	}
}

func TestSaveDropsOutdatedResultsAndAsksForRecalculation(test *testing.T) {
	book, filePath := openSampleFile(test)
	edit(test, book, summarySheet, "B3", "5")

	if err := book.Save(); err != nil {
		test.Fatal(err)
	}

	parts := readParts(test, filePath)
	summaryXML := parts["xl/worksheets/sheet2.xml"]
	for _, fragment := range []string{
		`<c r="B13" s="5"><f>B3+B4</f></c>`,
		`<c r="B14" s="0"><f>B13*2</f></c>`,
		`<c r="B16" s="0"><f>INDIRECT(&#34;B5&#34;)</f></c>`,
		`<c r="B17" s="0"><f>B6*24</f><v>9</v></c>`,
		`<c r="B20"><f t="shared" ref="B20:B22" si="0">A20*2</f><v>20</v></c>`,
	} {
		if !strings.Contains(summaryXML, fragment) {
			test.Errorf("saved sheet lacks %s", fragment)
		}
	}
	if !strings.Contains(parts["xl/workbook.xml"], `<calcPr calcId="191029" fullCalcOnLoad="1"/>`) {
		test.Errorf("the workbook does not ask for recalculation: %s", parts["xl/workbook.xml"])
	}

	for _, opened := range []*workbook.Workbook{book, reopen(test, filePath)} {
		total := cellAt(test, opened.Sheets[summarySheet], "B13")
		if !total.Stale || !total.Uncalculated {
			test.Errorf("B13 stays stale until a spreadsheet app recalculates it: %+v", total)
		}
	}
	if display := cellAt(test, reopen(test, filePath).Sheets[summarySheet], "B13").Display; display != "=B3+B4" {
		test.Errorf("B13 after reopening = %q", display)
	}
}

func TestSaveRefusesAFileThatChangedOnDisk(test *testing.T) {
	book, filePath := openSampleFile(test)
	edit(test, book, ordersSheet, "A2", "mine")

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filePath, later, later); err != nil {
		test.Fatal(err)
	}

	if err := book.Save(); !errors.Is(err, workbook.ErrChangedOnDisk) {
		test.Errorf("err = %v", err)
	}
	if display := cellAt(test, reopen(test, filePath).Sheets[ordersSheet], "A2").Display; display != "1001" {
		test.Errorf("the file on disk must be untouched, A2 = %q", display)
	}
	if !book.Dirty() {
		test.Error("the edits are still pending")
	}
}

func TestSaveCanBeRepeatedAndLeavesNothingBehind(test *testing.T) {
	book, filePath := openSampleFile(test)
	if err := os.Chmod(filePath, 0o600); err != nil {
		test.Fatal(err)
	}

	edit(test, book, ordersSheet, "A2", "first")
	if err := book.Save(); err != nil {
		test.Fatal(err)
	}
	edit(test, book, ordersSheet, "A2", "second")
	edit(test, book, ordersSheet, "A3", "")
	if err := book.Save(); err != nil {
		test.Fatal(err)
	}

	saved := reopen(test, filePath)
	if display := cellAt(test, saved.Sheets[ordersSheet], "A2").Display; display != "second" {
		test.Errorf("A2 = %q", display)
	}
	if display := cellAt(test, saved.Sheets[ordersSheet], "A3").Display; display != "" {
		test.Errorf("A3 = %q", display)
	}

	entries, err := os.ReadDir(filepath.Dir(filePath))
	if err != nil || len(entries) != 1 {
		test.Errorf("folder holds %d entries (%v), want only the workbook", len(entries), err)
	}
	if information, err := os.Stat(filePath); err != nil || information.Mode().Perm() != 0o600 {
		test.Errorf("permissions = %v (%v)", information.Mode().Perm(), err)
	}
}

func TestSaveNeedsAFile(test *testing.T) {
	if err := readSample(test).Save(); !errors.Is(err, workbook.ErrNoSourceFile) {
		test.Errorf("err = %v", err)
	}
}
