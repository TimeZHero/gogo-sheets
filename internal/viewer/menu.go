package viewer

import (
	"strings"

	"github.com/TimeZHero/gogo-sheets/internal/terminal"
)

const menuPadding = 2

type menuItem struct {
	label string
	run   func()
}

// menu is the list of actions shown over the grid.
type menu struct {
	open     bool
	items    []menuItem
	selected int
	left     int
	top      int
}

func (popup menu) width() int {
	width := 0
	for _, item := range popup.items {
		width = max(width, terminal.TextWidth(item.label))
	}

	return width + 2*menuPadding
}

func (popup menu) height() int {
	return len(popup.items) + 2
}

// openMenu shows items with the top-left corner at the given screen cell,
// moved as far as needed to fit the window.
func (viewer *Viewer) openMenu(items []menuItem, left int, top int) {
	viewer.commitEdit()
	if len(items) == 0 {
		return
	}

	popup := menu{open: true, items: items}
	popup.left = max(min(left, viewer.width-popup.width()), 0)
	popup.top = max(min(top, viewer.height-popup.height()), 0)
	viewer.menu = popup
}

// openMenuAtSelection is the keyboard way in: the menu opens under the active cell.
func (viewer *Viewer) openMenuAtSelection() {
	view := viewer.view()
	viewer.reveal(view.active)

	left, top := viewer.gutterWidth(), gridTop+view.active.Row-view.topRow+1
	for _, span := range viewer.spans {
		if span.column == view.active.Column {
			left = span.left
		}
	}

	viewer.openMenu(append(viewer.cellMenuItems(), viewer.sheetMenuItems()...), left, top)
}

// handleMenu takes every event while the menu is open: it picks an action or closes.
func (viewer *Viewer) handleMenu(event terminal.Event) {
	popup := &viewer.menu

	switch {
	case event.Kind == terminal.EventMouse && event.Mouse == terminal.MousePress:
		item := event.Row - popup.top - 1
		inside := event.Column >= popup.left && event.Column < popup.left+popup.width() && item >= 0 && item < len(popup.items)
		if inside && event.Button == terminal.MouseButtonLeft {
			viewer.runMenuItem(item)

			return
		}
		viewer.menu = menu{}
	case event.Kind == terminal.EventMouse:
	case event.Kind == terminal.EventKey && event.Key == terminal.KeyUp:
		popup.selected = (popup.selected + len(popup.items) - 1) % len(popup.items)
	case event.Kind == terminal.EventKey && (event.Key == terminal.KeyDown || event.Key == terminal.KeyTab):
		popup.selected = (popup.selected + 1) % len(popup.items)
	case event.Kind == terminal.EventKey && event.Key == terminal.KeyEnter:
		viewer.runMenuItem(popup.selected)
	default:
		viewer.menu = menu{}
	}
}

func (viewer *Viewer) runMenuItem(item int) {
	run := viewer.menu.items[item].run
	viewer.menu = menu{}
	run()
}

func (viewer *Viewer) drawMenu(frame *terminal.Frame) {
	popup := viewer.menu
	if !popup.open {
		return
	}

	width, bottom := popup.width(), popup.top+popup.height()-1
	line := strings.Repeat("─", width-2)
	frame.Write(popup.left, popup.top, width, "┌"+line+"┐", styleMenuBorder)
	frame.Write(popup.left, bottom, width, "└"+line+"┘", styleMenuBorder)

	for itemIndex, item := range popup.items {
		row := popup.top + 1 + itemIndex
		style := styleMenu
		if itemIndex == popup.selected {
			style = styleMenuSelected
		}

		frame.Write(popup.left, row, 1, verticalDivider, styleMenuBorder)
		frame.Fill(popup.left+1, row, width-2, 1, style)
		frame.Write(popup.left+menuPadding, row, width-2*menuPadding, item.label, style)
		frame.Write(popup.left+width-1, row, 1, verticalDivider, styleMenuBorder)
	}
}
