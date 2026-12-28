// Package terminal draws frames to a terminal and decodes its keyboard and mouse input.
package terminal

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
)

type Color struct {
	Red   uint8
	Green uint8
	Blue  uint8
}

type Style struct {
	Foreground    Color
	Background    Color
	Bold          bool
	Italic        bool
	Underline     bool
	Strikethrough bool
}

type ColorMode int

const (
	ColorTrue ColorMode = iota
	Color256
)

type frameCell struct {
	text  string
	style Style
	// The right half of a double-width character holds no text of its own.
	continuation bool
}

// Frame is one full screen of styled characters.
type Frame struct {
	Width  int
	Height int
	cells  []frameCell
}

func NewFrame(width int, height int, style Style) *Frame {
	frame := &Frame{Width: width, Height: height, cells: make([]frameCell, width*height)}
	frame.Fill(0, 0, width, height, style)

	return frame
}

func (frame *Frame) Fill(left int, top int, width int, height int, style Style) {
	for row := max(top, 0); row < min(top+height, frame.Height); row++ {
		for column := max(left, 0); column < min(left+width, frame.Width); column++ {
			frame.cells[row*frame.Width+column] = frameCell{text: " ", style: style}
		}
	}
}

// Write draws text in at most maximumWidth columns and returns the columns used.
func (frame *Frame) Write(left int, top int, maximumWidth int, text string, style Style) int {
	return frame.write(left, top, maximumWidth, text, style, false)
}

// WriteOver draws text like Write but keeps the background already on the frame.
func (frame *Frame) WriteOver(left int, top int, maximumWidth int, text string, style Style) int {
	return frame.write(left, top, maximumWidth, text, style, true)
}

func (frame *Frame) write(left int, top int, maximumWidth int, text string, style Style, keepBackground bool) int {
	if top < 0 || top >= frame.Height {
		return 0
	}

	limit := min(left+maximumWidth, frame.Width)
	column := left

	for _, character := range Sanitize(text) {
		width := runeWidth(character)
		if width == 0 {
			continue
		}
		if column+width > limit {
			break
		}
		if column >= 0 {
			for offset := range width {
				cell := &frame.cells[top*frame.Width+column+offset]
				cellStyle := style
				if keepBackground {
					cellStyle.Background = cell.style.Background
				}
				*cell = frameCell{style: cellStyle, continuation: offset > 0}
				if offset == 0 {
					cell.text = string(character)
				}
			}
		}
		column += width
	}

	return column - left
}

// Line returns the text of one row, for tests.
func (frame *Frame) Line(row int) string {
	var line strings.Builder
	for column := range frame.Width {
		line.WriteString(frame.cells[row*frame.Width+column].text)
	}

	return line.String()
}

func (frame *Frame) StyleAt(column int, row int) Style {
	return frame.cells[row*frame.Width+column].style
}

// Encode turns the frame into the escape sequences that paint it.
func (frame *Frame) Encode(mode ColorMode) []byte {
	var output bytes.Buffer

	for row := range frame.Height {
		output.WriteString("\x1b[")
		output.WriteString(strconv.Itoa(row + 1))
		output.WriteString(";1H")

		var current Style
		styled := false
		for column := range frame.Width {
			cell := frame.cells[row*frame.Width+column]
			if cell.continuation {
				continue
			}
			if !styled || cell.style != current {
				writeStyle(&output, cell.style, mode)
				current, styled = cell.style, true
			}
			output.WriteString(cell.text)
		}
	}
	output.WriteString("\x1b[0m")

	return output.Bytes()
}

func writeStyle(output *bytes.Buffer, style Style, mode ColorMode) {
	output.WriteString("\x1b[0")
	if style.Bold {
		output.WriteString(";1")
	}
	if style.Italic {
		output.WriteString(";3")
	}
	if style.Underline {
		output.WriteString(";4")
	}
	if style.Strikethrough {
		output.WriteString(";9")
	}
	writeColor(output, "38", style.Foreground, mode)
	writeColor(output, "48", style.Background, mode)
	output.WriteByte('m')
}

func writeColor(output *bytes.Buffer, target string, color Color, mode ColorMode) {
	output.WriteByte(';')
	output.WriteString(target)

	if mode == Color256 {
		output.WriteString(";5;")
		output.WriteString(strconv.Itoa(paletteIndex(color)))

		return
	}

	output.WriteString(";2;")
	output.WriteString(strconv.Itoa(int(color.Red)))
	output.WriteByte(';')
	output.WriteString(strconv.Itoa(int(color.Green)))
	output.WriteByte(';')
	output.WriteString(strconv.Itoa(int(color.Blue)))
}

const (
	paletteCubeStart = 16
	paletteGrayStart = 232
	paletteGraySteps = 24
	cubeLevels       = 6
)

// paletteIndex picks the closest of the 256 colours: the 24 greys for neutral
// colours, the 6×6×6 cube otherwise.
func paletteIndex(color Color) int {
	spread := int(max(color.Red, color.Green, color.Blue)) - int(min(color.Red, color.Green, color.Blue))
	if spread < 10 {
		level := (int(color.Red) + int(color.Green) + int(color.Blue)) / 3
		if level > 246 {
			return paletteCubeStart + cubeLevels*cubeLevels*cubeLevels - 1
		}
		if level < 4 {
			return paletteCubeStart
		}

		return paletteGrayStart + min((level-4)*paletteGraySteps/243, paletteGraySteps-1)
	}

	cubeLevel := func(channel uint8) int {
		return (int(channel)*(cubeLevels-1) + 127) / 255
	}

	return paletteCubeStart + cubeLevels*cubeLevels*cubeLevel(color.Red) + cubeLevels*cubeLevel(color.Green) + cubeLevel(color.Blue)
}

// Sanitize replaces every control character with a space, so text taken from a
// file can never send commands to the terminal.
func Sanitize(text string) string {
	clean := true
	for _, character := range text {
		if unicode.IsControl(character) || character == unicode.ReplacementChar {
			clean = false
			break
		}
	}
	if clean {
		return text
	}

	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}

		return character
	}, strings.ToValidUTF8(text, " "))
}

// TextWidth is the number of terminal columns text takes.
func TextWidth(text string) int {
	width := 0
	for _, character := range Sanitize(text) {
		width += runeWidth(character)
	}

	return width
}

var wideRanges = [][2]rune{
	{0x1100, 0x115F}, {0x2E80, 0xA4CF}, {0xAC00, 0xD7A3}, {0xF900, 0xFAFF},
	{0xFE30, 0xFE4F}, {0xFF00, 0xFF60}, {0xFFE0, 0xFFE6}, {0x1F300, 0x1FAFF}, {0x20000, 0x3FFFD},
}

func runeWidth(character rune) int {
	if unicode.In(character, unicode.Mn, unicode.Me, unicode.Cf) {
		return 0
	}
	for _, wide := range wideRanges {
		if character >= wide[0] && character <= wide[1] {
			return 2
		}
	}

	return 1
}
