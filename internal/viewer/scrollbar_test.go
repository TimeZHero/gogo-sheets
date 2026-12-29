package viewer

import (
	"testing"

	"github.com/TimeZHero/gogo-sheets/internal/terminal"
)

func TestScrollbarThumbFollowsThePosition(test *testing.T) {
	for _, testCase := range []struct {
		name                  string
		position              int
		thumbStart, thumbSize int
	}{
		{"top", 0, 10, 2},
		{"middle", 400, 14, 2},
		{"bottom", 800, 18, 2},
		{"past the end", 5000, 18, 2},
	} {
		bar := newScrollbar(10, 10, testCase.position, 200, 1000)
		if bar.thumbStart != testCase.thumbStart || bar.thumbLength != testCase.thumbSize {
			test.Errorf("%s: thumb at %d, %d long", testCase.name, bar.thumbStart, bar.thumbLength)
		}
	}

	bar := newScrollbar(10, 10, 0, 200, 1000)
	for thumbStart, position := range map[int]int{10: 0, 14: 400, 18: 800, 3: 0, 40: 800} {
		if got := bar.positionFor(thumbStart); got != position {
			test.Errorf("positionFor(%d) = %d, want %d", thumbStart, got, position)
		}
	}

	if whole := newScrollbar(0, 10, 0, 50, 20); whole.thumbLength != 10 || whole.positionFor(5) != 0 {
		test.Errorf("a view that shows everything has nothing to scroll: %+v", whole)
	}
}

func TestDraggingTheScrollbarsScrollsWithoutMovingTheSelection(test *testing.T) {
	viewer := newViewer(test)
	right, bottom := screenWidth-1, screenHeight-2
	frame := viewer.Render()

	if frame.StyleAt(right, gridTop) != styleScrollThumb || frame.StyleAt(right, gridTop+5) != styleScrollTrack {
		test.Fatal("the vertical thumb starts at the top of its track")
	}
	if frame.StyleAt(0, bottom) != styleScrollThumb || frame.StyleAt(right-1, bottom) != styleScrollTrack {
		test.Fatal("the horizontal thumb starts at the left of its track")
	}

	// Pressing the thumb and staying on it changes nothing.
	viewer.Handle(mouse(terminal.MousePress, right, gridTop))
	viewer.Handle(mouse(terminal.MouseDrag, right, gridTop))
	if viewer.view().topRow != 0 {
		test.Fatalf("top row = %d", viewer.view().topRow)
	}

	viewer.Handle(mouse(terminal.MouseDrag, right, gridTop+viewer.gridHeight()-1))
	viewer.Handle(mouse(terminal.MouseRelease, right, gridTop+viewer.gridHeight()-1))
	view := viewer.view()
	if want := view.rowCount - viewer.gridHeight(); view.topRow != want {
		test.Errorf("top row = %d, want the last screen (%d)", view.topRow, want)
	}
	if view.active.Row != 0 || viewer.drag != dragNone {
		test.Error("scrolling must not move the selection, and the drag ends on release")
	}
	if viewer.Render().StyleAt(right, gridTop+viewer.gridHeight()-1) != styleScrollThumb {
		test.Error("the thumb must be at the bottom")
	}

	// A press on the track brings the thumb there.
	viewer.Handle(mouse(terminal.MousePress, 80, bottom))
	if view.leftColumn == 0 {
		test.Fatalf("left column did not move: %+v", viewer.columnScrollbar())
	}
	jumped := view.leftColumn
	viewer.Handle(mouse(terminal.MouseDrag, 0, bottom))
	viewer.Handle(mouse(terminal.MouseRelease, 0, bottom))
	if view.leftColumn != 0 || jumped < 5 {
		test.Errorf("left column = %d after dragging back from %d", view.leftColumn, jumped)
	}
}

func TestScrollbarsDoNotSelectCellsOrOpenTheMenu(test *testing.T) {
	viewer := newViewer(test)
	selectCell(test, viewer, "C3")

	viewer.Handle(rightPress(screenWidth-1, gridTop+3))
	viewer.Handle(rightPress(20, screenHeight-2))
	if viewer.menu.open {
		test.Error("a right click on a scrollbar opens nothing")
	}

	viewer.Handle(mouse(terminal.MousePress, screenWidth-1, gridTop+3))
	viewer.Handle(mouse(terminal.MouseRelease, screenWidth-1, gridTop+3))
	if got := viewer.selectionName(); got != "C3" {
		test.Errorf("selection = %s", got)
	}
}
