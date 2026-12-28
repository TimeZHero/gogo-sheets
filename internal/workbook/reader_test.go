package workbook_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/TimeZHero/gogo-sheets/internal/sample"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

func readSample(test *testing.T) *workbook.Workbook {
	test.Helper()

	var archive bytes.Buffer
	if err := sample.Write(&archive); err != nil {
		test.Fatalf("build sample: %v", err)
	}

	book, err := workbook.Read(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if err != nil {
		test.Fatalf("read sample: %v", err)
	}

	return book
}

func cellAt(test *testing.T, sheet *workbook.Sheet, reference string) workbook.Cell {
	test.Helper()

	position, valid := workbook.ParsePosition(reference)
	if !valid {
		test.Fatalf("invalid reference %q", reference)
	}

	return sheet.Cells[position]
}

func TestReadSkipsHiddenSheets(test *testing.T) {
	book := readSample(test)

	var names []string
	for _, sheet := range book.Sheets {
		names = append(names, sheet.Name)
	}

	if got := strings.Join(names, ","); got != "Orders,Summary,Wide,Rules" {
		test.Fatalf("sheets = %s", got)
	}
}

func TestReadFormatsValues(test *testing.T) {
	book := readSample(test)
	orders, summary := book.Sheets[0], book.Sheets[1]

	cases := []struct {
		sheet     *workbook.Sheet
		reference string
		display   string
		kind      workbook.Kind
	}{
		{orders, "A1", "Order", workbook.KindText},
		{orders, "A2", "1001", workbook.KindNumber},
		{orders, "B2", "Northwind Traders", workbook.KindText},
		{orders, "C2", "12/9/2025", workbook.KindDate},
		{orders, "D2", "€ 149.50", workbook.KindNumber},
		{orders, "E3", "2.50%", workbook.KindNumber},
		{orders, "F2", "1,200", workbook.KindNumber},
		{orders, "G2", "FALSE", workbook.KindBoolean},
		{orders, "G3", "TRUE", workbook.KindBoolean},
		{orders, "H2", "Shipped", workbook.KindText},
		{orders, "H3", "Back ordered", workbook.KindText},
		{orders, "I6", "#DIV/0!", workbook.KindError},
		{orders, "I7", "Computed text", workbook.KindText},
		{summary, "A1", "Quarterly summary", workbook.KindText},
		{summary, "B3", "1,234,568", workbook.KindNumber},
		{summary, "B4", "-€ 4,520.50", workbook.KindNumber},
		{summary, "B5", "12.34%", workbook.KindNumber},
		{summary, "B6", "9:00", workbook.KindDate},
		{summary, "B7", "1/1/2026 18:00", workbook.KindDate},
		{summary, "B8", "6.02E+23", workbook.KindNumber},
		{summary, "B9", "0.3", workbook.KindNumber},
		{summary, "B10", "01/02/2026", workbook.KindDate},
		{summary, "B11", "2026-03-14", workbook.KindDate},
		{summary, "B12", "42", workbook.KindNumber},
	}

	for _, testCase := range cases {
		cell := cellAt(test, testCase.sheet, testCase.reference)
		if cell.Display != testCase.display || cell.Kind != testCase.kind {
			test.Errorf("%s!%s = %q (kind %d), want %q (kind %d)", testCase.sheet.Name, testCase.reference, cell.Display, cell.Kind, testCase.display, testCase.kind)
		}
	}
}

func TestReadKeepsStoredValueForTheFormulaBar(test *testing.T) {
	book := readSample(test)

	if raw := cellAt(test, book.Sheets[0], "E3").Raw; raw != "0.025" {
		test.Errorf("raw percent = %q", raw)
	}
	if raw := cellAt(test, book.Sheets[0], "C2").Raw; raw != "12/9/2025" {
		test.Errorf("raw date = %q", raw)
	}
}

func TestReadResolvesStyles(test *testing.T) {
	book := readSample(test)
	orders, summary := book.Sheets[0], book.Sheets[1]

	header := cellAt(test, orders, "A1").Style
	if header == nil || !header.Bold {
		test.Fatalf("header style = %+v", header)
	}
	if *header.FillColor != (workbook.Color{Red: 0x1F, Green: 0x6E, Blue: 0x43}) {
		test.Errorf("header fill = %+v, want the theme accent", *header.FillColor)
	}
	if *header.TextColor != (workbook.Color{Red: 0xFF, Green: 0xFF, Blue: 0xFF}) {
		test.Errorf("header text = %+v, want white", *header.TextColor)
	}

	warning := cellAt(test, orders, "I3").Style
	if warning == nil || !warning.Italic || *warning.TextColor != (workbook.Color{Red: 0xCC}) {
		test.Errorf("warning style = %+v", warning)
	}

	struck := cellAt(test, orders, "I8").Style
	if struck == nil || !struck.Underline || !struck.Strikethrough {
		test.Errorf("struck style = %+v", struck)
	}

	tinted := cellAt(test, orders, "I9").Style
	if tinted == nil || *tinted.FillColor != (workbook.Color{Red: 0xF8, Green: 0xCB, Blue: 0xAD}) {
		test.Errorf("tinted fill = %+v", tinted)
	}

	if alignment := cellAt(test, summary, "C3").Style.Alignment; alignment != workbook.AlignRight {
		test.Errorf("alignment = %d", alignment)
	}
}

func TestReadLayout(test *testing.T) {
	book := readSample(test)
	orders, summary, wide := book.Sheets[0], book.Sheets[1], book.Sheets[2]

	if orders.ColumnWidths[1] != 20 {
		test.Errorf("column B width = %d", orders.ColumnWidths[1])
	}
	if orders.RowCount != 61 || orders.ColumnCount != 9 {
		test.Errorf("orders extent = %d×%d", orders.RowCount, orders.ColumnCount)
	}
	if wide.RowCount != 300 || wide.ColumnCount != 60 {
		test.Errorf("wide extent = %d×%d", wide.RowCount, wide.ColumnCount)
	}

	merge, merged := summary.MergeAt(workbook.Position{Row: 0, Column: 2})
	if !merged || merge.First != (workbook.Position{}) || merge.Last != (workbook.Position{Row: 0, Column: 3}) {
		test.Errorf("merge = %+v (%v)", merge, merged)
	}
	if _, merged := summary.MergeAt(workbook.Position{Row: 1, Column: 0}); merged {
		test.Error("A2 must not be merged")
	}
}

func TestReadDecodesEscapedControlCharacters(test *testing.T) {
	book := readSample(test)

	display := cellAt(test, book.Sheets[0], "I5").Display
	if !strings.Contains(display, "\x1b[31m") || !strings.Contains(display, "\u009b") {
		test.Errorf("escapes were not decoded: %q", display)
	}
}

func TestReadRejectsOtherFiles(test *testing.T) {
	if _, err := workbook.Read(strings.NewReader("plain text"), 10); !errors.Is(err, workbook.ErrNotWorkbook) {
		test.Errorf("plain text: %v", err)
	}

	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	part, _ := writer.Create("readme.txt")
	_, _ = part.Write([]byte("not a workbook"))
	_ = writer.Close()

	if _, err := workbook.Read(bytes.NewReader(archive.Bytes()), int64(archive.Len())); !errors.Is(err, workbook.ErrNotWorkbook) {
		test.Errorf("zip without workbook: %v", err)
	}
}

func TestReferences(test *testing.T) {
	names := map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 701: "ZZ", 702: "AAA", 16383: "XFD"}
	for column, name := range names {
		if got := workbook.ColumnName(column); got != name {
			test.Errorf("ColumnName(%d) = %s, want %s", column, got, name)
		}

		position, valid := workbook.ParsePosition(name + "7")
		if !valid || position.Column != column || position.Row != 6 {
			test.Errorf("ParsePosition(%s7) = %+v (%v)", name, position, valid)
		}
	}

	for _, invalid := range []string{"", "7", "A", "A0", "XFE1", "A1048577", "A1B"} {
		if _, valid := workbook.ParsePosition(invalid); valid {
			test.Errorf("ParsePosition(%q) must fail", invalid)
		}
	}

	if cellRange, valid := workbook.ParseRange("C3:A1"); !valid || cellRange.First != (workbook.Position{}) || cellRange.CellCount() != 9 {
		test.Errorf("ParseRange = %+v (%v)", cellRange, valid)
	}
}
