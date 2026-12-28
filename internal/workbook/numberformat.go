package workbook

import (
	"math"
	"strconv"
	"strings"
	"time"
)

type formatKind int

const (
	formatGeneral formatKind = iota
	formatNumber
	formatDate
	formatText
)

const (
	dateYear     = 'y'
	dateMonth    = 'M'
	dateDay      = 'd'
	dateHour     = 'h'
	dateMinute   = 'm'
	dateSecond   = 's'
	dateMeridiem = 'a'

	// Serial 2958465 is 31 December 9999, the last date a spreadsheet can hold.
	maximumDateSerial = 2_958_465
	secondsPerDay     = 86_400
)

type formatToken struct {
	literal string
	symbol  rune
}

type dateToken struct {
	part    rune
	count   int
	literal string
}

type numberFormat struct {
	kind       formatKind
	decimals   int
	grouping   bool
	percent    bool
	scientific bool
	prefix     string
	suffix     string
	dateTokens []dateToken
	twelveHour bool
}

var builtinFormatCodes = map[int]string{
	1: "0", 2: "0.00", 3: "#,##0", 4: "#,##0.00",
	9: "0%", 10: "0.00%", 11: "0.00E+00",
	14: "m/d/yyyy", 15: "d-mmm-yy", 16: "d-mmm", 17: "mmm-yy",
	18: "h:mm AM/PM", 19: "h:mm:ss AM/PM", 20: "h:mm", 21: "h:mm:ss", 22: "m/d/yyyy h:mm",
	37: "#,##0", 38: "#,##0", 39: "#,##0.00", 40: "#,##0.00",
	45: "mm:ss", 46: "[h]:mm:ss", 47: "mm:ss", 48: "0.0E+00", 49: "@",
}

func parseNumberFormat(code string) numberFormat {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "general") {
		return numberFormat{kind: formatGeneral}
	}

	tokens := firstSectionTokens(trimmed)
	for _, token := range tokens {
		if token.literal != "" {
			continue
		}
		if token.symbol == '@' {
			return numberFormat{kind: formatText}
		}
		if strings.ContainsRune("ymdhsYMDHS", token.symbol) {
			return parseDateFormat(tokens)
		}
	}

	return parseDecimalFormat(tokens)
}

// firstSectionTokens splits the positive-number section of a format code into
// literals and format symbols, dropping colours, conditions and padding.
func firstSectionTokens(code string) []formatToken {
	var tokens []formatToken
	characters := []rune(code)

	for offset := 0; offset < len(characters); offset++ {
		character := characters[offset]

		switch character {
		case ';':
			return tokens
		case '"':
			closing := offset + 1
			for closing < len(characters) && characters[closing] != '"' {
				closing++
			}
			tokens = append(tokens, formatToken{literal: string(characters[offset+1 : closing])})
			offset = closing
		case '\\':
			if offset+1 < len(characters) {
				tokens = append(tokens, formatToken{literal: string(characters[offset+1])})
				offset++
			}
		case '_', '*':
			offset++
		case '[':
			closing := offset + 1
			for closing < len(characters) && characters[closing] != ']' {
				closing++
			}
			tokens = append(tokens, bracketTokens(string(characters[offset+1:closing]))...)
			offset = closing
		default:
			tokens = append(tokens, formatToken{symbol: character})
		}
	}

	return tokens
}

func bracketTokens(content string) []formatToken {
	if currency, isCurrency := strings.CutPrefix(content, "$"); isCurrency {
		symbol, _, _ := strings.Cut(currency, "-")
		if symbol == "" {
			return nil
		}

		return []formatToken{{literal: symbol}}
	}

	if content == "" || strings.Trim(strings.ToLower(content), "hms") != "" {
		return nil
	}

	// Elapsed time such as [h] is shown as plain hours.
	var tokens []formatToken
	for _, character := range content {
		tokens = append(tokens, formatToken{symbol: character})
	}

	return tokens
}

func parseDecimalFormat(tokens []formatToken) numberFormat {
	format := numberFormat{kind: formatNumber}
	var prefix, suffix strings.Builder
	seenPlaceholder, afterPoint, pendingComma := false, false, false

	addLiteral := func(text string) {
		if seenPlaceholder {
			suffix.WriteString(text)
		} else {
			prefix.WriteString(text)
		}
	}

	for tokenIndex := 0; tokenIndex < len(tokens); tokenIndex++ {
		token := tokens[tokenIndex]
		if token.literal != "" {
			addLiteral(token.literal)
			continue
		}

		switch token.symbol {
		case '0', '#', '?':
			seenPlaceholder = true
			suffix.Reset()
			if afterPoint && !format.scientific {
				format.decimals++
			}
			if pendingComma {
				format.grouping = true
				pendingComma = false
			}
		case '.':
			afterPoint = true
		case ',':
			if seenPlaceholder {
				pendingComma = true
			} else {
				addLiteral(",")
			}
		case '%':
			format.percent = true
			addLiteral("%")
		case 'E', 'e':
			format.scientific = true
			if tokenIndex+1 < len(tokens) && strings.ContainsRune("+-", tokens[tokenIndex+1].symbol) {
				tokenIndex++
			}
		default:
			addLiteral(string(token.symbol))
		}
	}

	if !seenPlaceholder {
		return numberFormat{kind: formatGeneral}
	}

	format.prefix = prefix.String()
	format.suffix = suffix.String()

	return format
}

func parseDateFormat(tokens []formatToken) numberFormat {
	format := numberFormat{kind: formatDate}

	for tokenIndex := 0; tokenIndex < len(tokens); tokenIndex++ {
		token := tokens[tokenIndex]
		if token.literal != "" {
			format.dateTokens = append(format.dateTokens, dateToken{literal: token.literal})
			continue
		}

		if consumed := meridiemLength(tokens[tokenIndex:]); consumed > 0 {
			format.twelveHour = true
			format.dateTokens = append(format.dateTokens, dateToken{part: dateMeridiem})
			tokenIndex += consumed - 1
			continue
		}

		lowered := toLowerRune(token.symbol)
		switch lowered {
		case 'y', 'm', 'd', 'h', 's':
			count := 1
			for tokenIndex+1 < len(tokens) && tokens[tokenIndex+1].literal == "" && toLowerRune(tokens[tokenIndex+1].symbol) == lowered {
				count++
				tokenIndex++
			}
			part := lowered
			if lowered == 'm' {
				part = dateMonth
			}
			format.dateTokens = append(format.dateTokens, dateToken{part: part, count: count})
		case '0':
			// Fractional seconds are not shown.
		case '.':
			if tokenIndex+1 < len(tokens) && tokens[tokenIndex+1].symbol == '0' {
				continue
			}
			format.dateTokens = append(format.dateTokens, dateToken{literal: "."})
		default:
			format.dateTokens = append(format.dateTokens, dateToken{literal: string(token.symbol)})
		}
	}

	resolveMinutes(format.dateTokens)

	return format
}

func meridiemLength(tokens []formatToken) int {
	for _, marker := range []string{"am/pm", "a/p"} {
		if len(tokens) < len(marker) {
			continue
		}
		matches := true
		for markerIndex, expected := range marker {
			if tokens[markerIndex].literal != "" || toLowerRune(tokens[markerIndex].symbol) != expected {
				matches = false
				break
			}
		}
		if matches {
			return len(marker)
		}
	}

	return 0
}

// An "m" means minutes when it follows hours or precedes seconds, months otherwise.
func resolveMinutes(tokens []dateToken) {
	neighbour := func(start int, step int) rune {
		for tokenIndex := start + step; tokenIndex >= 0 && tokenIndex < len(tokens); tokenIndex += step {
			if tokens[tokenIndex].part != 0 {
				return tokens[tokenIndex].part
			}
		}

		return 0
	}

	for tokenIndex := range tokens {
		if tokens[tokenIndex].part != dateMonth {
			continue
		}
		if neighbour(tokenIndex, -1) == dateHour || neighbour(tokenIndex, 1) == dateSecond {
			tokens[tokenIndex].part = dateMinute
		}
	}
}

func toLowerRune(character rune) rune {
	if character >= 'A' && character <= 'Z' {
		return character + ('a' - 'A')
	}

	return character
}

func (format numberFormat) render(value float64, usesDate1904 bool) (string, Kind) {
	switch format.kind {
	case formatDate:
		if value < 0 || value > maximumDateSerial {
			return formatGeneralNumber(value), KindNumber
		}

		return format.renderDate(serialToTime(value, usesDate1904)), KindDate
	case formatNumber:
		return format.renderDecimal(value), KindNumber
	default:
		return formatGeneralNumber(value), KindNumber
	}
}

func (format numberFormat) renderDecimal(value float64) string {
	if format.percent {
		value *= 100
	}

	var digits string
	if format.scientific {
		digits = strconv.FormatFloat(math.Abs(value), 'E', format.decimals, 64)
	} else {
		digits = strconv.FormatFloat(math.Abs(value), 'f', format.decimals, 64)
		if format.grouping {
			digits = groupThousands(digits)
		}
	}

	text := format.prefix + digits + format.suffix
	if value < 0 && strings.ContainsAny(digits, "123456789") {
		return "-" + text
	}

	return text
}

func groupThousands(digits string) string {
	whole, fraction, hasFraction := strings.Cut(digits, ".")

	var grouped strings.Builder
	for digitIndex, digit := range whole {
		if digitIndex > 0 && (len(whole)-digitIndex)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(digit)
	}

	if hasFraction {
		return grouped.String() + "." + fraction
	}

	return grouped.String()
}

func (format numberFormat) renderDate(moment time.Time) string {
	var text strings.Builder

	for _, token := range format.dateTokens {
		switch token.part {
		case 0:
			text.WriteString(token.literal)
		case dateYear:
			if token.count <= 2 {
				text.WriteString(padded(moment.Year()%100, 2))
			} else {
				text.WriteString(padded(moment.Year(), 4))
			}
		case dateMonth:
			switch token.count {
			case 1, 2:
				text.WriteString(padded(int(moment.Month()), token.count))
			case 3:
				text.WriteString(moment.Month().String()[:3])
			case 4:
				text.WriteString(moment.Month().String())
			default:
				text.WriteString(moment.Month().String()[:1])
			}
		case dateDay:
			switch token.count {
			case 1, 2:
				text.WriteString(padded(moment.Day(), token.count))
			case 3:
				text.WriteString(moment.Weekday().String()[:3])
			default:
				text.WriteString(moment.Weekday().String())
			}
		case dateHour:
			hour := moment.Hour()
			if format.twelveHour {
				hour %= 12
				if hour == 0 {
					hour = 12
				}
			}
			text.WriteString(padded(hour, token.count))
		case dateMinute:
			text.WriteString(padded(moment.Minute(), token.count))
		case dateSecond:
			text.WriteString(padded(moment.Second(), token.count))
		case dateMeridiem:
			if moment.Hour() < 12 {
				text.WriteString("AM")
			} else {
				text.WriteString("PM")
			}
		}
	}

	return text.String()
}

func padded(value int, width int) string {
	digits := strconv.Itoa(value)
	if len(digits) < width {
		return strings.Repeat("0", width-len(digits)) + digits
	}

	return digits
}

func serialToTime(serial float64, usesDate1904 bool) time.Time {
	// 30 December 1899 makes serial 61 land on 1 March 1900, matching spreadsheets
	// that count the non-existent 29 February 1900.
	epoch := time.Date(1899, time.December, 30, 0, 0, 0, 0, time.UTC)
	if usesDate1904 {
		epoch = time.Date(1904, time.January, 1, 0, 0, 0, 0, time.UTC)
	}

	days := math.Floor(serial)
	seconds := math.Round((serial - days) * secondsPerDay)

	return epoch.AddDate(0, 0, int(days)).Add(time.Duration(seconds) * time.Second)
}

// formatGeneralNumber shows at most ten significant digits, which hides
// floating-point noise such as 0.30000000000000004.
func formatGeneralNumber(value float64) string {
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(value, 'g', 10, 64), 64)
	if err != nil {
		return strconv.FormatFloat(value, 'g', -1, 64)
	}

	magnitude := math.Abs(rounded)
	if magnitude != 0 && (magnitude >= 1e11 || magnitude < 1e-9) {
		return strconv.FormatFloat(rounded, 'E', -1, 64)
	}

	return strconv.FormatFloat(rounded, 'f', -1, 64)
}
