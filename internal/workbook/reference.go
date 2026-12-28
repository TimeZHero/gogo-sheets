package workbook

import (
	"strconv"
	"strings"
)

const (
	maximumRows    = 1_048_576
	maximumColumns = 16_384
	alphabetSize   = 26
)

// ColumnName turns a zero-based column into its letters: 0 is A, 26 is AA.
func ColumnName(column int) string {
	name := ""
	for remaining := column + 1; remaining > 0; remaining = (remaining - 1) / alphabetSize {
		name = string(rune('A'+(remaining-1)%alphabetSize)) + name
	}

	return name
}

func (position Position) Reference() string {
	return ColumnName(position.Column) + strconv.Itoa(position.Row+1)
}

// ParsePosition reads a cell reference such as "B7" or "$B$7".
func ParsePosition(reference string) (Position, bool) {
	column, row, offset := 0, 0, 0

	for ; offset < len(reference); offset++ {
		letter := reference[offset]
		if letter == '$' {
			continue
		}
		if letter >= 'a' && letter <= 'z' {
			letter -= 'a' - 'A'
		}
		if letter < 'A' || letter > 'Z' {
			break
		}
		column = column*alphabetSize + int(letter-'A') + 1
		if column > maximumColumns {
			return Position{}, false
		}
	}

	for ; offset < len(reference); offset++ {
		digit := reference[offset]
		if digit == '$' {
			continue
		}
		if digit < '0' || digit > '9' {
			return Position{}, false
		}
		row = row*10 + int(digit-'0')
		if row > maximumRows {
			return Position{}, false
		}
	}

	if column == 0 || row == 0 {
		return Position{}, false
	}

	return Position{Row: row - 1, Column: column - 1}, true
}

// ParseRange reads "A1:C3"; a single reference is a one-cell range.
func ParseRange(reference string) (Range, bool) {
	firstReference, lastReference, isSpan := strings.Cut(reference, ":")
	first, valid := ParsePosition(firstReference)
	if !valid {
		return Range{}, false
	}
	if !isSpan {
		return Range{First: first, Last: first}, true
	}

	last, valid := ParsePosition(lastReference)
	if !valid {
		return Range{}, false
	}

	return NewRange(first, last), true
}
