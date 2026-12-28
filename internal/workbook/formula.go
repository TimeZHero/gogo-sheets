package workbook

import (
	"strconv"
	"strings"
)

type referenceCorner struct {
	position       Position
	columnAbsolute bool
	rowAbsolute    bool
}

type formulaReference struct {
	// Empty means the sheet the formula is on.
	sheetName string
	first     referenceCorner
	last      referenceCorner
}

func (reference formulaReference) cellRange() Range {
	return NewRange(reference.first.position, reference.last.position)
}

// referenceToken is one reference inside a formula's text, with where it sits.
type referenceToken struct {
	// prefixStart is where the sheet prefix begins; it equals start without one.
	prefixStart int
	start       int
	end         int
	reference   formulaReference
	isRange     bool
	// wholeColumns is a reference such as B:D, which has no rows.
	wholeColumns bool
}

type scannedFormula struct {
	tokens []referenceToken
	// volatile: the formula reads cells chosen at calculation time (INDIRECT, OFFSET).
	volatile bool
	// opaque: part of the formula could not be read (names, tables, other
	// workbooks, row ranges), so its references are not all known.
	opaque bool
}

// formulaDependencies is what a formula reads. Formulas are never evaluated;
// this only tells which results an edit makes outdated.
type formulaDependencies struct {
	references []formulaReference
	// everything: any edit may change the result.
	everything bool
}

var volatileFunctions = map[string]bool{"INDIRECT": true, "OFFSET": true}

func parseDependencies(formula string) formulaDependencies {
	scanned := scanFormula(formula)
	dependencies := formulaDependencies{everything: scanned.volatile || scanned.opaque}
	for _, token := range scanned.tokens {
		dependencies.references = append(dependencies.references, token.reference)
	}

	return dependencies
}

// scanFormula finds the cell references in a formula. Whatever it cannot
// classify makes the formula opaque, so a result is never shown as current,
// nor a reference left unshifted, when the scan might have missed something.
func scanFormula(formula string) scannedFormula {
	var scanned scannedFormula
	sheetName, prefixStart := "", -1

	for offset := 0; offset < len(formula); {
		character := formula[offset]

		switch {
		case character == '"':
			offset = skipStringLiteral(formula, offset)
		case character == '#':
			offset++
			for offset < len(formula) && strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZ0/!?", formula[offset]) >= 0 {
				offset++
			}
			sheetName, prefixStart = "", -1
		case character == '[':
			scanned.opaque = true

			return scanned
		case character == '\'':
			name, next, valid := quotedSheetName(formula, offset)
			if !valid {
				scanned.opaque = true

				return scanned
			}
			sheetName, prefixStart, offset = name, offset, next
		case character >= '0' && character <= '9':
			for offset < len(formula) && isWordCharacter(formula[offset]) {
				offset++
			}
			// A row range such as 1:5.
			if offset < len(formula) && formula[offset] == ':' {
				scanned.opaque = true

				return scanned
			}
		case isWordCharacter(character):
			wordStart := offset
			for offset < len(formula) && isWordCharacter(formula[offset]) {
				offset++
			}
			word := formula[wordStart:offset]

			if offset < len(formula) && formula[offset] == '!' {
				sheetName, prefixStart = word, wordStart
				offset++

				continue
			}
			if offset < len(formula) && formula[offset] == '(' {
				scanned.volatile = scanned.volatile || volatileFunctions[strings.ToUpper(word)]

				continue
			}
			if prefixStart < 0 && (strings.EqualFold(word, "TRUE") || strings.EqualFold(word, "FALSE")) {
				continue
			}

			token, next, valid := parseReference(formula, wordStart, offset)
			if !valid {
				scanned.opaque = true

				return scanned
			}
			token.reference.sheetName = sheetName
			token.prefixStart = token.start
			if prefixStart >= 0 {
				token.prefixStart = prefixStart
			}
			sheetName, prefixStart = "", -1
			offset = next
			scanned.tokens = append(scanned.tokens, token)
		default:
			offset++
		}
	}

	return scanned
}

func skipStringLiteral(formula string, offset int) int {
	for offset++; offset < len(formula); offset++ {
		if formula[offset] != '"' {
			continue
		}
		// A doubled quote is a quote inside the literal.
		if offset+1 < len(formula) && formula[offset+1] == '"' {
			offset++

			continue
		}

		return offset + 1
	}

	return offset
}

// quotedSheetName reads 'Sheet name'! and returns the offset after the exclamation mark.
func quotedSheetName(formula string, offset int) (string, int, bool) {
	var name strings.Builder
	for offset++; offset < len(formula); offset++ {
		if formula[offset] != '\'' {
			name.WriteByte(formula[offset])

			continue
		}
		if offset+1 < len(formula) && formula[offset+1] == '\'' {
			name.WriteByte('\'')
			offset++

			continue
		}
		if offset+1 < len(formula) && formula[offset+1] == '!' {
			return name.String(), offset + 2, true
		}

		break
	}

	return "", offset, false
}

func isWordCharacter(character byte) bool {
	return character == '$' || character == '_' || character == '.' || character >= 0x80 ||
		(character >= '0' && character <= '9') || (character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z')
}

// parseReference reads the word at [start, end), and the part after a colon
// when there is one, as a cell, a cell range or a range of whole columns.
func parseReference(formula string, start int, end int) (referenceToken, int, bool) {
	first, wholeColumn, valid := parseCorner(formula[start:end])
	if !valid {
		return referenceToken{}, end, false
	}

	token := referenceToken{start: start, end: end, reference: formulaReference{first: first, last: first}}
	if end >= len(formula) || formula[end] != ':' {
		return token, end, !wholeColumn
	}

	lastEnd := end + 1
	for lastEnd < len(formula) && isWordCharacter(formula[lastEnd]) {
		lastEnd++
	}
	last, lastWholeColumn, valid := parseCorner(formula[end+1 : lastEnd])
	if !valid || wholeColumn != lastWholeColumn {
		return referenceToken{}, end, false
	}
	if wholeColumn {
		first.position.Row, first.rowAbsolute = 0, true
		last.position.Row, last.rowAbsolute = maximumRows-1, true
	}

	token.end, token.isRange, token.wholeColumns = lastEnd, true, wholeColumn
	token.reference.first, token.reference.last = first, last

	return token, lastEnd, true
}

// parseCorner reads "B7", "$B$7" or, for whole columns, "B".
func parseCorner(word string) (corner referenceCorner, wholeColumn bool, valid bool) {
	rest := word
	if trimmed, absolute := strings.CutPrefix(rest, "$"); absolute {
		corner.columnAbsolute, rest = true, trimmed
	}

	letters := 0
	for letters < len(rest) && ((rest[letters] >= 'A' && rest[letters] <= 'Z') || (rest[letters] >= 'a' && rest[letters] <= 'z')) {
		letters++
	}
	if letters == 0 || letters > 3 {
		return referenceCorner{}, false, false
	}
	columnLetters, rest := rest[:letters], rest[letters:]

	if rest == "" {
		position, valid := ParsePosition(columnLetters + "1")
		corner.position = position

		return corner, true, valid
	}

	if trimmed, absolute := strings.CutPrefix(rest, "$"); absolute {
		corner.rowAbsolute, rest = true, trimmed
	}
	for _, digit := range []byte(rest) {
		if digit < '0' || digit > '9' {
			return referenceCorner{}, false, false
		}
	}

	position, valid := ParsePosition(columnLetters + rest)
	corner.position = position

	return corner, false, valid
}

const brokenReference = "#REF!"

func (corner referenceCorner) text(wholeColumn bool) string {
	var text strings.Builder
	if corner.columnAbsolute {
		text.WriteByte('$')
	}
	text.WriteString(ColumnName(corner.position.Column))
	if wholeColumn {
		return text.String()
	}
	if corner.rowAbsolute {
		text.WriteByte('$')
	}
	text.WriteString(strconv.Itoa(corner.position.Row + 1))

	return text.String()
}

func (token referenceToken) text() string {
	if !token.isRange {
		return token.reference.first.text(false)
	}

	return token.reference.first.text(token.wholeColumns) + ":" + token.reference.last.text(token.wholeColumns)
}

// rewriteFormula replaces references in a formula. rewrite returns the new
// text for a token, whether that text also replaces the sheet prefix, and
// whether anything changes at all.
func rewriteFormula(formula string, rewrite func(token referenceToken) (replacement string, withPrefix bool, changed bool)) string {
	scanned := scanFormula(formula)

	var rewritten strings.Builder
	copied := 0
	for _, token := range scanned.tokens {
		replacement, withPrefix, changed := rewrite(token)
		if !changed {
			continue
		}

		start := token.start
		if withPrefix {
			start = token.prefixStart
		}
		rewritten.WriteString(formula[copied:start])
		rewritten.WriteString(replacement)
		copied = token.end
	}
	if copied == 0 {
		return formula
	}
	rewritten.WriteString(formula[copied:])

	return rewritten.String()
}

// shiftFormula moves the relative parts of every reference, which is what a
// shared formula means for each cell that reuses it.
func shiftFormula(formula string, rows int, columns int) string {
	if rows == 0 && columns == 0 {
		return formula
	}

	return rewriteFormula(formula, func(token referenceToken) (string, bool, bool) {
		first, firstValid := token.reference.first.shifted(rows, columns)
		last, lastValid := token.reference.last.shifted(rows, columns)
		if !firstValid || !lastValid {
			return brokenReference, false, true
		}
		token.reference.first, token.reference.last = first, last

		return token.text(), false, true
	})
}

func (corner referenceCorner) shifted(rows int, columns int) (referenceCorner, bool) {
	if !corner.rowAbsolute {
		corner.position.Row += rows
	}
	if !corner.columnAbsolute {
		corner.position.Column += columns
	}

	return corner, corner.position.Row >= 0 && corner.position.Row < maximumRows &&
		corner.position.Column >= 0 && corner.position.Column < maximumColumns
}

// sheetPrefix writes a sheet name as formulas spell it, quoted when needed.
func sheetPrefix(name string) string {
	simple := name != ""
	for offset := 0; offset < len(name); offset++ {
		character := name[offset]
		isLetter := (character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z') || character == '_'
		isDigit := character >= '0' && character <= '9'
		if !isLetter && !(isDigit && offset > 0) {
			simple = false
			break
		}
	}
	if simple {
		return name + "!"
	}

	return "'" + strings.ReplaceAll(name, "'", "''") + "'!"
}
