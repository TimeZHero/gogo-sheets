package viewer

import (
	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

var (
	colorSheet          = terminal.Color{Red: 0xFF, Green: 0xFF, Blue: 0xFF}
	colorText           = terminal.Color{Red: 0x20, Green: 0x21, Blue: 0x24}
	colorMutedText      = terminal.Color{Red: 0x5F, Green: 0x63, Blue: 0x68}
	colorChrome         = terminal.Color{Red: 0xF8, Green: 0xF9, Blue: 0xFA}
	colorChromeSelected = terminal.Color{Red: 0xD3, Green: 0xE3, Blue: 0xFD}
	colorGridLine       = terminal.Color{Red: 0xDA, Green: 0xDC, Blue: 0xE0}
	colorAccent         = terminal.Color{Red: 0x1A, Green: 0x73, Blue: 0xE8}
	colorBrand          = terminal.Color{Red: 0x18, Green: 0x80, Blue: 0x38}
	colorOutside        = terminal.Color{Red: 0xF1, Green: 0xF3, Blue: 0xF4}
	colorError          = terminal.Color{Red: 0xC5, Green: 0x22, Blue: 0x1F}
	colorScrollTrack    = terminal.Color{Red: 0xEE, Green: 0xF0, Blue: 0xF2}
	colorScrollThumb    = terminal.Color{Red: 0xBD, Green: 0xC1, Blue: 0xC6}
)

const selectionTint = 0.16

var (
	styleSheet         = terminal.Style{Foreground: colorText, Background: colorSheet}
	styleChrome        = terminal.Style{Foreground: colorMutedText, Background: colorChrome}
	styleChromeActive  = terminal.Style{Foreground: colorText, Background: colorChromeSelected, Bold: true}
	styleTitle         = terminal.Style{Foreground: colorText, Background: colorChrome, Bold: true}
	styleBrand         = terminal.Style{Foreground: colorBrand, Background: colorChrome, Bold: true}
	styleActiveTab     = terminal.Style{Foreground: colorBrand, Background: colorSheet, Bold: true}
	styleActiveMarker  = terminal.Style{Foreground: colorAccent, Bold: true}
	styleFormulaLabel  = terminal.Style{Foreground: colorMutedText, Background: colorSheet, Italic: true}
	styleOutside       = terminal.Style{Foreground: colorMutedText, Background: colorOutside}
	styleChromeDivider = terminal.Style{Foreground: colorGridLine, Background: colorChrome}
	styleSheetDivider  = terminal.Style{Foreground: colorGridLine, Background: colorSheet}
	styleStatus        = terminal.Style{Foreground: colorBrand, Background: colorChrome, Bold: true}
	styleStatusError   = terminal.Style{Foreground: colorError, Background: colorChrome, Bold: true}
	styleEditor        = terminal.Style{Foreground: colorText, Background: colorSheet, Underline: true}
	styleEditorCursor  = terminal.Style{Foreground: colorSheet, Background: colorAccent}
	styleStale         = terminal.Style{Foreground: colorMutedText, Italic: true}
	styleScrollTrack   = terminal.Style{Foreground: colorMutedText, Background: colorScrollTrack}
	styleScrollThumb   = terminal.Style{Foreground: colorMutedText, Background: colorScrollThumb}
	styleMenu          = terminal.Style{Foreground: colorText, Background: colorChrome}
	styleMenuBorder    = terminal.Style{Foreground: colorMutedText, Background: colorChrome}
	styleMenuSelected  = terminal.Style{Foreground: colorSheet, Background: colorAccent, Bold: true}
)

func toTerminalColor(color workbook.Color) terminal.Color {
	return terminal.Color{Red: color.Red, Green: color.Green, Blue: color.Blue}
}

// blend mixes overlay into base; amount 0 keeps base, 1 gives overlay.
func blend(base terminal.Color, overlay terminal.Color, amount float64) terminal.Color {
	mix := func(from uint8, to uint8) uint8 {
		return uint8(float64(from) + (float64(to)-float64(from))*amount + 0.5)
	}

	return terminal.Color{
		Red:   mix(base.Red, overlay.Red),
		Green: mix(base.Green, overlay.Green),
		Blue:  mix(base.Blue, overlay.Blue),
	}
}
