package terminal

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseEvent(test *testing.T) {
	cases := []struct {
		name     string
		input    string
		expected Event
		consumed int
	}{
		{"letter", "q", Event{Kind: EventKey, Key: KeyRune, Rune: 'q'}, 1},
		{"accented letter", "è", Event{Kind: EventKey, Key: KeyRune, Rune: 'è'}, 2},
		{"enter", "\r", Event{Kind: EventKey, Key: KeyEnter}, 1},
		{"interrupt", "\x03", Event{Kind: EventKey, Key: KeyInterrupt}, 1},
		{"lone escape", "\x1b", Event{Kind: EventKey, Key: KeyEscape}, 1},
		{"arrow", "\x1b[A", Event{Kind: EventKey, Key: KeyUp}, 3},
		{"application arrow", "\x1bOD", Event{Kind: EventKey, Key: KeyLeft}, 3},
		{"shift arrow", "\x1b[1;2C", Event{Kind: EventKey, Key: KeyRight, Shift: true}, 6},
		{"page down", "\x1b[6~", Event{Kind: EventKey, Key: KeyPageDown}, 4},
		{"control page up", "\x1b[5;5~", Event{Kind: EventKey, Key: KeyPageUp, Control: true}, 6},
		{"back tab", "\x1b[Z", Event{Kind: EventKey, Key: KeyBackTab, Shift: true}, 3},
		{"press", "\x1b[<0;12;5M", Event{Kind: EventMouse, Mouse: MousePress, Column: 11, Row: 4}, 10},
		{"shift press", "\x1b[<4;1;1M", Event{Kind: EventMouse, Mouse: MousePress, Shift: true}, 9},
		{"release", "\x1b[<0;12;5m", Event{Kind: EventMouse, Mouse: MouseRelease, Column: 11, Row: 4}, 10},
		{"drag", "\x1b[<32;3;9M", Event{Kind: EventMouse, Mouse: MouseDrag, Column: 2, Row: 8}, 10},
		{"wheel down", "\x1b[<65;3;9M", Event{Kind: EventMouse, Mouse: MouseWheelDown, Button: 1, Column: 2, Row: 8}, 10},
		{"control letter", "\x13", Event{Kind: EventKey, Key: KeyRune, Rune: 's', Control: true}, 1},
		{"quit letter", "\x11", Event{Kind: EventKey, Key: KeyRune, Rune: 'q', Control: true}, 1},
		{"backspace", "\x7f", Event{Kind: EventKey, Key: KeyBackspace}, 1},
		{"delete", "\x1b[3~", Event{Kind: EventKey, Key: KeyDelete}, 4},
		{"edit key", "\x1bOQ", Event{Kind: EventKey, Key: KeyEditCell}, 3},
		{"edit key, other terminals", "\x1b[12~", Event{Kind: EventKey, Key: KeyEditCell}, 5},
		{"paste", "\x1b[200~a\tb\n\x1b[31m\x1b[201~", Event{Kind: EventPaste, Text: "a\tb\n\x1b[31m"}, 21},
		{"right button", "\x1b[<2;3;9M", Event{Kind: EventMouse, Mouse: MousePress, Button: 2, Column: 2, Row: 8}, 9},
	}

	for _, testCase := range cases {
		event, consumed, recognised := ParseEvent([]byte(testCase.input))
		if !recognised || event != testCase.expected || consumed != testCase.consumed {
			test.Errorf("%s: got %+v consumed %d recognised %v", testCase.name, event, consumed, recognised)
		}
	}
}

func TestParseEventWaitsForTheRestOfASequence(test *testing.T) {
	for _, partial := range []string{"\x1b[", "\x1b[<0;12", "\x1bO", "\xc3", "\x1b[200~half a paste"} {
		if _, consumed, _ := ParseEvent([]byte(partial)); consumed != 0 {
			test.Errorf("%q consumed %d bytes", partial, consumed)
		}
	}
}

func TestParseEventDropsUnknownInput(test *testing.T) {
	for _, unknown := range []string{"\x1b[99~", "\x1b[<0;1M", "\x00", "\x1b[" + strings.Repeat("1", 80)} {
		_, consumed, recognised := ParseEvent([]byte(unknown))
		if recognised || consumed == 0 {
			test.Errorf("%q: consumed %d recognised %v", unknown, consumed, recognised)
		}
	}
}

func TestFrameNeverEmitsControlCharactersFromText(test *testing.T) {
	frame := NewFrame(40, 1, Style{})
	frame.Write(0, 0, 40, "a\x1b[31mb\u009b2Jc\x07d\te\nf", Style{})

	if line := strings.TrimRight(frame.Line(0), " "); line != "a [31mb 2Jc d e f" {
		test.Errorf("line = %q", line)
	}

	painted := frame.Encode(ColorTrue)
	body := painted[bytes.IndexByte(painted, 'm')+1 : bytes.LastIndex(painted, []byte("\x1b[0m"))]
	if bytes.ContainsAny(body, "\x1b\x07\t\n") || bytes.Contains(body, []byte("\u009b")) {
		test.Errorf("painted text carries control characters: %q", body)
	}
}

func TestFrameClipsAndMeasuresWideText(test *testing.T) {
	frame := NewFrame(6, 1, Style{})

	if used := frame.Write(0, 0, 5, "日本語", Style{}); used != 4 {
		test.Errorf("used = %d, want two double-width characters", used)
	}
	if width := TextWidth("日本語 café"); width != 11 {
		test.Errorf("width = %d", width)
	}
	if line := frame.Line(0); line != "日本  " {
		test.Errorf("line = %q", line)
	}
}

func TestWriteOverKeepsTheBackground(test *testing.T) {
	background := Color{Red: 10, Green: 20, Blue: 30}
	frame := NewFrame(4, 1, Style{Background: background})
	frame.WriteOver(0, 0, 4, "ab", Style{Bold: true})

	if style := frame.StyleAt(1, 0); style.Background != background || !style.Bold {
		test.Errorf("style = %+v", style)
	}
}

func TestEncodeUsesThePaletteWhenAsked(test *testing.T) {
	frame := NewFrame(1, 1, Style{Foreground: Color{Red: 255}, Background: Color{Red: 255, Green: 255, Blue: 255}})

	if painted := string(frame.Encode(Color256)); !strings.Contains(painted, "38;5;196;48;5;231m") {
		test.Errorf("painted = %q", painted)
	}
	if painted := string(frame.Encode(ColorTrue)); !strings.Contains(painted, "38;2;255;0;0;48;2;255;255;255m") {
		test.Errorf("painted = %q", painted)
	}
}

func TestTitleSequenceCannotBeEndedByTheFileName(test *testing.T) {
	sequence := TitleSequence("report\x1b\\\x1b]52;c;evil\x07\u009c.xlsx")

	if want := "\x1b]0;report \\ ]52;c;evil  .xlsx\x1b\\"; sequence != want {
		test.Errorf("sequence = %q, want %q", sequence, want)
	}
}
