package workbook

import (
	"testing"
)

func TestParseDependencies(test *testing.T) {
	cases := []struct {
		formula    string
		references []string
		everything bool
	}{
		{"B3+B4", []string{"B3:B3", "B4:B4"}, false},
		{"SUM($A$1:C3)*2", []string{"A1:C3"}, false},
		{"SUM(Orders!D2:D61)", []string{"Orders!D2:D61"}, false},
		{"'My sheet''s'!A1+1", []string{"My sheet's!A1:A1"}, false},
		{"SUM(A:B)", []string{"A1:B1048576"}, false},
		{`IF(A1="B2;C3","D4",TRUE)`, []string{"A1:A1"}, false},
		{"LOG10(A1)+1E5+2.5e3", []string{"A1:A1"}, false},
		{"IFERROR(A1/B1,#N/A)", []string{"A1:A1", "B1:B1"}, false},
		{"_xlfn.XLOOKUP(A1,B:B,C:C)", []string{"A1:A1", "B1:B1048576", "C1:C1048576"}, false},
		{"A1*tax_rate", nil, true},
		{"INDIRECT(\"B3\")", nil, true},
		{"OFFSET(A1,1,1)", nil, true},
		{"SUM(1:3)", nil, true},
		{"Table1[Amount]", nil, true},
		{"[1]Sheet1!A1", nil, true},
		{"Sheet1:Sheet3!A1", nil, true},
		{"Orders!total", nil, true},
	}

	for _, testCase := range cases {
		dependencies := parseDependencies(testCase.formula)
		if dependencies.everything != testCase.everything {
			test.Errorf("%s: everything = %v", testCase.formula, dependencies.everything)

			continue
		}
		if testCase.everything {
			continue
		}

		var found []string
		for _, reference := range dependencies.references {
			cellRange := reference.cellRange()
			name := cellRange.First.Reference() + ":" + cellRange.Last.Reference()
			if reference.sheetName != "" {
				name = reference.sheetName + "!" + name
			}
			found = append(found, name)
		}
		if len(found) != len(testCase.references) {
			test.Errorf("%s: references = %v", testCase.formula, found)

			continue
		}
		for referenceIndex, expected := range testCase.references {
			if found[referenceIndex] != expected {
				test.Errorf("%s: references = %v, want %v", testCase.formula, found, testCase.references)
			}
		}
	}
}

func TestShiftFormulaMovesOnlyRelativeParts(test *testing.T) {
	cases := []struct {
		formula  string
		rows     int
		columns  int
		expected string
	}{
		{"A20*$B$1+C$2", 2, 1, "B22*$B$1+D$2"},
		{"SUM(A1:B2)&\"A1\"", 1, 0, "SUM(A2:B3)&\"A1\""},
		{"Orders!D2*'My sheet'!$A1", 3, 0, "Orders!D5*'My sheet'!$A4"},
		{"SUM(A:B)+A1", 5, 1, "SUM(B:C)+B6"},
		{"A1+B2", -1, 0, "#REF!+B1"},
		{"A1", 0, 0, "A1"},
	}

	for _, testCase := range cases {
		if got := shiftFormula(testCase.formula, testCase.rows, testCase.columns); got != testCase.expected {
			test.Errorf("shiftFormula(%s, %d, %d) = %s, want %s", testCase.formula, testCase.rows, testCase.columns, got, testCase.expected)
		}
	}
}

func TestSheetPrefix(test *testing.T) {
	for name, expected := range map[string]string{"Orders": "Orders!", "Q1 2026": "'Q1 2026'!", "Bob's": "'Bob''s'!", "2026": "'2026'!"} {
		if got := sheetPrefix(name); got != expected {
			test.Errorf("sheetPrefix(%s) = %s, want %s", name, got, expected)
		}
	}
}
