package workbook

import (
	"math"
	"strconv"
)

type xmlFlag struct {
	Value string `xml:"val,attr"`
}

// An empty element such as <b/> means true.
func (flag *xmlFlag) enabled() bool {
	if flag == nil {
		return false
	}

	return flag.Value != "0" && flag.Value != "false" && flag.Value != "none"
}

type xmlColor struct {
	RGB   string  `xml:"rgb,attr"`
	Theme *int    `xml:"theme,attr"`
	Tint  float64 `xml:"tint,attr"`
}

type xmlFont struct {
	Bold      *xmlFlag  `xml:"b"`
	Italic    *xmlFlag  `xml:"i"`
	Underline *xmlFlag  `xml:"u"`
	Strike    *xmlFlag  `xml:"strike"`
	Color     *xmlColor `xml:"color"`
}

type xmlFill struct {
	Pattern struct {
		Type       string    `xml:"patternType,attr"`
		Foreground *xmlColor `xml:"fgColor"`
	} `xml:"patternFill"`
}

type xmlCellFormat struct {
	NumberFormatID int `xml:"numFmtId,attr"`
	FontID         int `xml:"fontId,attr"`
	FillID         int `xml:"fillId,attr"`
	Alignment      *struct {
		Horizontal string `xml:"horizontal,attr"`
	} `xml:"alignment"`
}

type xmlStyles struct {
	NumberFormats []struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	} `xml:"numFmts>numFmt"`
	Fonts       []xmlFont       `xml:"fonts>font"`
	Fills       []xmlFill       `xml:"fills>fill"`
	CellFormats []xmlCellFormat `xml:"cellXfs>xf"`
}

type xmlThemeColor struct {
	System struct {
		Last string `xml:"lastClr,attr"`
	} `xml:"sysClr"`
	RGB struct {
		Value string `xml:"val,attr"`
	} `xml:"srgbClr"`
}

func (color xmlThemeColor) hex() string {
	if color.RGB.Value != "" {
		return color.RGB.Value
	}

	return color.System.Last
}

type xmlTheme struct {
	Scheme struct {
		Dark1   xmlThemeColor `xml:"dk1"`
		Light1  xmlThemeColor `xml:"lt1"`
		Dark2   xmlThemeColor `xml:"dk2"`
		Light2  xmlThemeColor `xml:"lt2"`
		Accent1 xmlThemeColor `xml:"accent1"`
		Accent2 xmlThemeColor `xml:"accent2"`
		Accent3 xmlThemeColor `xml:"accent3"`
		Accent4 xmlThemeColor `xml:"accent4"`
		Accent5 xmlThemeColor `xml:"accent5"`
		Accent6 xmlThemeColor `xml:"accent6"`
	} `xml:"themeElements>clrScheme"`
}

type themeColors []Color

// The order styles refer to: light 1, dark 1, light 2, dark 2, then the six accents.
func defaultThemeColors() themeColors {
	return themeColors{
		{Red: 0xFF, Green: 0xFF, Blue: 0xFF}, {Red: 0x00, Green: 0x00, Blue: 0x00},
		{Red: 0xE7, Green: 0xE6, Blue: 0xE6}, {Red: 0x44, Green: 0x54, Blue: 0x6A},
		{Red: 0x44, Green: 0x72, Blue: 0xC4}, {Red: 0xED, Green: 0x7D, Blue: 0x31},
		{Red: 0xA5, Green: 0xA5, Blue: 0xA5}, {Red: 0xFF, Green: 0xC0, Blue: 0x00},
		{Red: 0x5B, Green: 0x9B, Blue: 0xD5}, {Red: 0x70, Green: 0xAD, Blue: 0x47},
	}
}

func (theme xmlTheme) colors() themeColors {
	colors := defaultThemeColors()
	scheme := theme.Scheme
	ordered := []xmlThemeColor{
		scheme.Light1, scheme.Dark1, scheme.Light2, scheme.Dark2,
		scheme.Accent1, scheme.Accent2, scheme.Accent3, scheme.Accent4, scheme.Accent5, scheme.Accent6,
	}

	for colorIndex, themeColor := range ordered {
		if parsed, valid := parseHexColor(themeColor.hex()); valid {
			colors[colorIndex] = parsed
		}
	}

	return colors
}

func (colors themeColors) resolve(color *xmlColor) *Color {
	if color == nil {
		return nil
	}

	var resolved Color
	switch {
	case color.RGB != "":
		parsed, valid := parseHexColor(color.RGB)
		if !valid {
			return nil
		}
		resolved = parsed
	case color.Theme != nil && *color.Theme >= 0 && *color.Theme < len(colors):
		resolved = colors[*color.Theme]
	default:
		return nil
	}

	resolved.Red = tintChannel(resolved.Red, color.Tint)
	resolved.Green = tintChannel(resolved.Green, color.Tint)
	resolved.Blue = tintChannel(resolved.Blue, color.Tint)

	return &resolved
}

// A negative tint darkens towards black, a positive one lightens towards white.
func tintChannel(channel uint8, tint float64) uint8 {
	value := float64(channel)
	switch {
	case tint < 0:
		value *= 1 + math.Max(tint, -1)
	case tint > 0:
		value += (255 - value) * math.Min(tint, 1)
	}

	return uint8(math.Round(value))
}

// parseHexColor accepts RRGGBB and AARRGGBB.
func parseHexColor(hex string) (Color, bool) {
	if len(hex) == 8 {
		hex = hex[2:]
	}
	if len(hex) != 6 {
		return Color{}, false
	}

	packed, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return Color{}, false
	}

	return Color{Red: uint8(packed >> 16), Green: uint8(packed >> 8), Blue: uint8(packed)}, true
}

type cellFormat struct {
	style  *Style
	number numberFormat
}

type styleSheet struct {
	formats []cellFormat
}

func (styles styleSheet) format(formatID int) cellFormat {
	if formatID < 0 || formatID >= len(styles.formats) {
		return cellFormat{}
	}

	return styles.formats[formatID]
}

func buildStyleSheet(source xmlStyles, colors themeColors) styleSheet {
	customCodes := make(map[int]string, len(source.NumberFormats))
	for _, numberFormat := range source.NumberFormats {
		customCodes[numberFormat.ID] = numberFormat.Code
	}

	styles := styleSheet{formats: make([]cellFormat, 0, len(source.CellFormats))}
	for _, definition := range source.CellFormats {
		code, isCustom := customCodes[definition.NumberFormatID]
		if !isCustom {
			code = builtinFormatCodes[definition.NumberFormatID]
		}

		style := Style{}
		if definition.FontID >= 0 && definition.FontID < len(source.Fonts) {
			font := source.Fonts[definition.FontID]
			style.Bold = font.Bold.enabled()
			style.Italic = font.Italic.enabled()
			style.Underline = font.Underline.enabled()
			style.Strikethrough = font.Strike.enabled()
			style.TextColor = colors.resolve(font.Color)
		}
		if definition.FillID >= 0 && definition.FillID < len(source.Fills) {
			fill := source.Fills[definition.FillID]
			if fill.Pattern.Type == "solid" {
				style.FillColor = colors.resolve(fill.Pattern.Foreground)
			}
		}
		if definition.Alignment != nil {
			switch definition.Alignment.Horizontal {
			case "left":
				style.Alignment = AlignLeft
			case "center", "centerContinuous":
				style.Alignment = AlignCenter
			case "right":
				style.Alignment = AlignRight
			}
		}

		format := cellFormat{number: parseNumberFormat(code)}
		if style != (Style{}) {
			format.style = &style
		}
		styles.formats = append(styles.formats, format)
	}

	return styles
}
