// Package sample builds a demonstration workbook that holds every case the
// viewer handles, for tests and for trying the viewer by hand.
package sample

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

// Cell formats defined in stylesXML, by position.
const (
	formatDefault = iota
	formatHeader
	formatDate
	formatCurrency
	formatPercent
	formatGrouped
	formatTitle
	formatWarning
	formatTime
	formatDateTime
	formatScientific
	formatRightAligned
	formatStruck
	formatHighlight
	formatEuropeanDate
	formatCentered
)

const (
	orderCount      = 60
	wideRowCount    = 300
	wideColumnCount = 60
	firstOrderDate  = 46_000
)

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/worksheets/sheet2.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/worksheets/sheet3.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/worksheets/sheet4.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/worksheets/sheet5.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/calcChain.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.calcChain+xml"/>
<Override PartName="/xl/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/>
<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>
<Override PartName="/xl/sharedStrings.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml"/>
</Types>`

const rootRelationshipsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`

const workbookXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets>
<sheet name="Orders" sheetId="1" r:id="rId1"/>
<sheet name="Summary" sheetId="2" r:id="rId2"/>
<sheet name="Archive" sheetId="3" state="hidden" r:id="rId3"/>
<sheet name="Wide" sheetId="4" r:id="rId4"/>
<sheet name="Rules" sheetId="5" r:id="rId8"/>
</sheets>
<calcPr calcId="191029"/>
</workbook>`

const workbookRelationshipsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet2.xml"/>
<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet3.xml"/>
<Relationship Id="rId4" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet4.xml"/>
<Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme" Target="theme/theme1.xml"/>
<Relationship Id="rId6" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
<Relationship Id="rId7" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/>
<Relationship Id="rId8" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet5.xml"/>
<Relationship Id="rId9" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/calcChain" Target="calcChain.xml"/>
</Relationships>`

// The order spreadsheet apps calculate formulas in; it names cells, so it is
// wrong as soon as rows or columns move.
const calcChainXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<calcChain xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<c r="I7" i="1"/><c r="B13" i="2"/><c r="B14"/><c r="B15"/><c r="B16"/><c r="B17"/><c r="B20"/><c r="B21"/><c r="B22"/><c r="B1" i="3"/>
</calcChain>`

const themeXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="Sample">
<a:themeElements><a:clrScheme name="Sample">
<a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1>
<a:lt1><a:sysClr val="window" lastClr="FFFFFF"/></a:lt1>
<a:dk2><a:srgbClr val="44546A"/></a:dk2>
<a:lt2><a:srgbClr val="E7E6E6"/></a:lt2>
<a:accent1><a:srgbClr val="1F6E43"/></a:accent1>
<a:accent2><a:srgbClr val="ED7D31"/></a:accent2>
<a:accent3><a:srgbClr val="A5A5A5"/></a:accent3>
<a:accent4><a:srgbClr val="FFC000"/></a:accent4>
<a:accent5><a:srgbClr val="5B9BD5"/></a:accent5>
<a:accent6><a:srgbClr val="70AD47"/></a:accent6>
</a:clrScheme></a:themeElements>
</a:theme>`

const stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<numFmts count="2">
<numFmt numFmtId="164" formatCode="[$€-410]\ #,##0.00"/>
<numFmt numFmtId="165" formatCode="dd/mm/yyyy"/>
</numFmts>
<fonts count="5">
<font><sz val="11"/><name val="Calibri"/></font>
<font><b/><color theme="0"/><sz val="11"/><name val="Calibri"/></font>
<font><b/><sz val="14"/><name val="Calibri"/></font>
<font><i/><color rgb="FFCC0000"/><sz val="11"/><name val="Calibri"/></font>
<font><u/><strike/><sz val="11"/><name val="Calibri"/></font>
</fonts>
<fills count="5">
<fill><patternFill patternType="none"/></fill>
<fill><patternFill patternType="gray125"/></fill>
<fill><patternFill patternType="solid"><fgColor theme="4"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FFFFF2CC"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor theme="5" tint="0.6"/></patternFill></fill>
</fills>
<borders count="1"><border/></borders>
<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="16">
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="1" fillId="2" borderId="0" xfId="0"/>
<xf numFmtId="14" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="10" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="3" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="2" fillId="3" borderId="0" xfId="0"><alignment horizontal="center"/></xf>
<xf numFmtId="0" fontId="3" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="20" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="22" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="11" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment horizontal="right"/></xf>
<xf numFmtId="0" fontId="4" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="0" fillId="4" borderId="0" xfId="0"/>
<xf numFmtId="165" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment horizontal="center"/></xf>
</cellXfs>
</styleSheet>`

// The second entry is rich text with a phonetic hint that must not be shown.
const sharedStringsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="3" uniqueCount="3">
<si><t>Shipped</t></si>
<si><r><rPr><b/></rPr><t>Back</t></r><r><t xml:space="preserve"> ordered</t></r><rPh sb="0" eb="1"><t>hidden</t></rPh></si>
<si><t>Pending</t></si>
</sst>`

var customers = []string{"Northwind Traders", "Blue Harbor", "Juniper & Sons", "Atlas Freight", "Lumen Works", "Cedar Lane"}

// Write stores the sample workbook in destination as an .xlsx file.
func Write(destination io.Writer) error {
	parts := []struct {
		name    string
		content string
	}{
		{"[Content_Types].xml", contentTypesXML},
		{"_rels/.rels", rootRelationshipsXML},
		{"xl/workbook.xml", workbookXML},
		{"xl/_rels/workbook.xml.rels", workbookRelationshipsXML},
		{"xl/theme/theme1.xml", themeXML},
		{"xl/styles.xml", stylesXML},
		{"xl/sharedStrings.xml", sharedStringsXML},
		{"xl/worksheets/sheet1.xml", ordersSheet()},
		{"xl/worksheets/sheet2.xml", summarySheet()},
		// Hidden, but its formula still follows what happens to the sheet it reads.
		{"xl/worksheets/sheet3.xml", worksheet("", "", row(1, text(0, formatDefault, "Not shown")+formula(1, formatDefault, "Orders!D2", "149.5")))},
		{"xl/worksheets/sheet4.xml", wideSheet()},
		{"xl/worksheets/sheet5.xml", rulesSheet()},
		{"xl/calcChain.xml", calcChainXML},
	}

	archive := zip.NewWriter(destination)
	for _, part := range parts {
		writer, err := archive.Create(part.name)
		if err != nil {
			return fmt.Errorf("add %s: %w", part.name, err)
		}
		if _, err := io.WriteString(writer, part.content); err != nil {
			return fmt.Errorf("write %s: %w", part.name, err)
		}
	}

	return archive.Close()
}

func ordersSheet() string {
	var rows strings.Builder

	headers := []string{"Order", "Customer", "Date", "Amount", "Discount", "Units", "Paid", "Status", "Notes"}
	var headerCells strings.Builder
	for column, header := range headers {
		headerCells.WriteString(text(column, formatHeader, header))
	}
	rows.WriteString(row(1, headerCells.String()))

	for order := range orderCount {
		rowNumber := order + 2
		amountFormat := formatCurrency
		cells := number(0, formatDefault, float64(1001+order)) +
			text(1, formatDefault, customers[order%len(customers)]) +
			number(2, formatDate, float64(firstOrderDate+order*3)) +
			number(3, amountFormat, 149.5+float64(order*order)*7.25) +
			number(4, formatPercent, float64(order%5)*0.025) +
			number(5, formatGrouped, float64(1200+order*731)) +
			boolean(6, order%3 != 0) +
			shared(7, order%3)

		switch order {
		case 0:
			cells += text(8, formatDefault, "First order of the quarter, delivered ahead of schedule to the main warehouse")
		case 1:
			cells += text(8, formatWarning, "Payment overdue")
		case 2:
			cells += text(8, formatDefault, "多言語テキスト café ☕ naïve")
		case 3:
			// Control characters a hostile file could use to send commands to the terminal.
			cells += text(8, formatDefault, "safe_x001B_[31m_x001B_]0;title_x0007_\u009b2Jtext\ttab")
		case 4:
			cells += failure(8, "#DIV/0!")
		case 5:
			cells += formulaText(8, "Computed text")
		case 6:
			cells += text(8, formatStruck, "Cancelled")
		case 7:
			cells += text(8, formatHighlight, "Review")
		}
		rows.WriteString(row(rowNumber, cells))
	}

	columns := `<cols><col min="1" max="1" width="8" customWidth="1"/><col min="2" max="2" width="20" customWidth="1"/><col min="4" max="4" width="14" customWidth="1"/><col min="9" max="9" width="16" customWidth="1"/></cols>`

	return worksheet(columns, "", rows.String())
}

func summarySheet() string {
	rows := row(1, text(0, formatTitle, "Quarterly summary")+blank(1, formatTitle)+blank(2, formatTitle)+blank(3, formatTitle)) +
		row(3, text(0, formatDefault, "Revenue")+number(1, formatGrouped, 1234567.891)+text(2, formatRightAligned, "right")+text(3, formatCentered, "mid")) +
		row(4, text(0, formatDefault, "Loss")+number(1, formatCurrency, -4520.5)) +
		row(5, text(0, formatDefault, "Growth")+number(1, formatPercent, 0.1234)) +
		row(6, text(0, formatDefault, "Opens at")+number(1, formatTime, 0.375)) +
		row(7, text(0, formatDefault, "Closed on")+number(1, formatDateTime, 46023.75)) +
		row(8, text(0, formatDefault, "Avogadro")+number(1, formatScientific, 6.02214076e23)) +
		row(9, text(0, formatDefault, "Ratio")+number(1, formatDefault, 0.1+0.2)) +
		row(10, text(0, formatDefault, "Due")+number(1, formatEuropeanDate, 46054)) +
		row(11, text(0, formatDefault, "ISO date")+`<c r="B11" t="d"><v>2026-03-14</v></c>`) +
		// A cell without a reference takes the column after the previous one.
		row(12, text(0, formatDefault, "Implicit")+`<c><v>42</v></c>`) +
		row(13, text(0, formatDefault, "Total")+formula(1, formatGrouped, "B3+B4", "1230047.391")) +
		// Reads another formula, so it goes stale along with it.
		row(14, text(0, formatDefault, "Double")+formula(1, formatDefault, "B13*2", "2460094.782")) +
		row(15, text(0, formatDefault, "All orders")+formula(1, formatCurrency, "SUM(Orders!D2:D61)", "510072.5")) +
		// What INDIRECT reads cannot be told from the text.
		row(16, text(0, formatDefault, "Lookup")+formula(1, formatDefault, `INDIRECT("B5")`, "0.1234")) +
		row(17, text(0, formatDefault, "Hours")+formula(1, formatDefault, "B6*24", "9")) +
		// A formula the file holds without a result.
		row(18, text(0, formatDefault, "Not calculated")+`<c r="B18"><f>B9*2</f></c>`) +
		row(20, number(0, formatDefault, 10)+`<c r="B20"><f t="shared" ref="B20:B22" si="0">A20*2</f><v>20</v></c>`) +
		row(21, number(0, formatDefault, 20)+`<c r="B21"><f t="shared" si="0"/><v>40</v></c>`) +
		row(22, number(0, formatDefault, 30)+`<c r="B22"><f t="shared" si="0"/><v>60</v></c>`) +
		// Rows as other writers produce them: empty, and with a width hint.
		`<row r="24" spans="1:2"/>` +
		`<row r="25" spans="1:2"><c r="A25"><v>1</v></c><c r="B25"><v>2</v></c></row>` +
		// An empty cell that only carries a format is not shown, yet it has to survive a save.
		row(26, blank(0, formatPercent)+number(1, formatDefault, 26))

	return worksheet(`<cols><col min="1" max="1" width="14" customWidth="1"/></cols>`, `<mergeCells count="1"><mergeCell ref="A1:D1"/></mergeCells>`, rows)
}

// rulesSheet has conditional formatting, a feature that names cell ranges
// gogo-sheets does not read: its rows and columns cannot be inserted or deleted.
func rulesSheet() string {
	rows := row(1, text(0, formatHeader, "Score")) + row(2, number(0, formatDefault, 3)) + row(3, number(0, formatDefault, 9))
	rules := `<conditionalFormatting sqref="A2:A3"><cfRule type="colorScale" priority="1"><colorScale><cfvo type="min"/><cfvo type="max"/><color rgb="FFFFFFFF"/><color rgb="FF63BE7B"/></colorScale></cfRule></conditionalFormatting>`

	return worksheet("", rules, rows)
}

func wideSheet() string {
	var rows strings.Builder
	for rowIndex := range wideRowCount {
		var cells strings.Builder
		for column := range wideColumnCount {
			cells.WriteString(number(column, formatDefault, float64((rowIndex+1)*(column+1))))
		}
		rows.WriteString(row(rowIndex+1, cells.String()))
	}

	return worksheet("", "", rows.String())
}

// worksheet takes what goes before the cells (column settings) and after them
// (merged areas, conditional formatting).
func worksheet(columns string, trailer string, rows string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + columns + `<sheetData>` + rows + `</sheetData>` + trailer + `</worksheet>`
}

// row takes the cells without their row number and fills it in.
func row(rowNumber int, cells string) string {
	return fmt.Sprintf(`<row r="%d">%s</row>`, rowNumber, strings.ReplaceAll(cells, rowPlaceholder, fmt.Sprint(rowNumber)))
}

const rowPlaceholder = "{row}"

func reference(column int) string {
	return workbook.ColumnName(column) + rowPlaceholder
}

func text(column int, format int, content string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(content))

	return fmt.Sprintf(`<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, reference(column), format, escaped.String())
}

func number(column int, format int, value float64) string {
	return fmt.Sprintf(`<c r="%s" s="%d"><v>%v</v></c>`, reference(column), format, value)
}

func formula(column int, format int, expression string, result string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(expression))

	return fmt.Sprintf(`<c r="%s" s="%d"><f>%s</f><v>%s</v></c>`, reference(column), format, escaped.String(), result)
}

func blank(column int, format int) string {
	return fmt.Sprintf(`<c r="%s" s="%d"/>`, reference(column), format)
}

func boolean(column int, value bool) string {
	stored := 0
	if value {
		stored = 1
	}

	return fmt.Sprintf(`<c r="%s" t="b"><v>%d</v></c>`, reference(column), stored)
}

func shared(column int, stringIndex int) string {
	return fmt.Sprintf(`<c r="%s" t="s"><v>%d</v></c>`, reference(column), stringIndex)
}

func failure(column int, code string) string {
	return fmt.Sprintf(`<c r="%s" t="e"><v>%s</v></c>`, reference(column), code)
}

func formulaText(column int, result string) string {
	return fmt.Sprintf(`<c r="%s" t="str"><f>A1&amp;""</f><v>%s</v></c>`, reference(column), result)
}
