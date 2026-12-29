# CONTEXT.md

## Language

**Workbook**:
One spreadsheet file: an ordered list of sheets.

**Sheet**:
One grid of cells in a workbook, with a name shown on its tab. Hidden sheets are loaded but not shown.

**Part**:
One file inside the .xlsx archive, such as the styles or one sheet.

**Cell**:
One box of the grid that holds a value.

**Position**:
Where a cell is: a zero-based row and column. Its reference is the spreadsheet form, such as `B7`.

**Range**:
A rectangle of cells between two corner positions.

**Merged area**:
A range the file declares as one cell. Its top-left cell holds the value and stands for the whole area.

**Stored value**:
What the file holds for a cell, before formatting: `0.025`.

**Display value**:
The stored value as its number format shows it: `2.50%`.

**Number format**:
The pattern that turns a stored number into its display value: decimals, grouping, percent, currency or a date layout.

**Serial**:
A date stored as a count of days, with the time as a fraction of a day.

**Shared string**:
A text stored once in the workbook and referred to by cells.

**Theme colour**:
A colour a style refers to by position in the workbook's palette, optionally lightened or darkened by a tint.

**Frame**:
One full screen of styled characters, built in memory and painted in one write.

**Session**:
The period the viewer owns the terminal: raw input, the alternate screen and mouse reporting.

**Event**:
One key press or mouse action decoded from the terminal's input.

**Chrome**:
Everything around the grid: title, formula bar, column headers, gutter and sheet tabs.

**Gutter**:
The strip on the left that shows row numbers.

**Name box**:
The field on the left of the formula bar that shows the selection's reference.

**Formula bar**:
The line that shows the stored value of the active cell.

**Sheet view**:
What the person sees of one sheet: scroll position, selection and the column widths they changed. Each sheet keeps its own.

**Column span**:
The screen columns one sheet column occupies in the current layout.

**Active cell**:
The cell the formula bar describes; the corner of the selection that stays put.

**Extent**:
The corner of the selection opposite the active cell; the one that moves when the selection grows.

**Selection**:
The range between the active cell and the extent.

**Selection summary**:
The sum, average and count of a selection of more than one cell, shown beside the tabs.

**Scrollbar**:
The strip on the right and the one above the tabs that show where the view is in the sheet. Its track is the whole strip; its thumb is the part that stands for what is on screen and can be dragged.

**Divider**:
The vertical line between two columns. In the header it is the handle that resizes the column on its left.

**Editor**:
The text being typed into the active cell, drawn over it until it is committed or cancelled.

**Commit**:
Storing the editor's text in the cell. Cancelling leaves the cell as it was.

**Change**:
One cell before and after an edit.

**Step**:
What one action did (a typed value, a cleared selection, a paste, rows inserted, a sheet renamed), undone and redone as one.

**Structure operation**:
Inserting or deleting rows or columns of a sheet. The cells that remain keep their order.

**Sheet change**:
A sheet added, deleted or renamed.

**Blocker**:
A feature of the file that names cell ranges gogo-sheets does not rewrite (conditional formatting, a named range, a chart). While one applies, structure operations are refused.

**Menu**:
The list of actions for the selection or a tab, opened with a right-click or `Ctrl+O`.

**Dirty**:
A workbook that differs from its file.

**Source**:
Where in the file a cell was read from. The cell is copied from there on save, wherever it has moved to.

**Dependencies**:
The cells a formula reads, as far as its text tells.

**Shared formula**:
One formula text stored in one cell and reused by its neighbours, each with the references shifted.

**Uncalculated**:
A formula the file holds without a result.

**Outdated**:
A formula that read a cell which was deleted: its result no longer matches its text.

**Stale**:
A formula result that may be outdated: uncalculated, outdated, or reading an edited cell or another stale formula.

**Broken reference**:
`#REF!` in a formula, in place of a reference to a deleted cell or sheet.

**Status**:
The one-line message in the title row: saved, a refusal, or a warning.

**App bundle**:
The macOS application (`GogoSheets.app`) that Finder launches for a spreadsheet; it opens the viewer in the chosen terminal application.

**Launcher**:
What turns a double-clicked file into a terminal running the viewer: a throwaway shell script for most terminals, a tab configuration for Warp.

**Tab configuration**:
Warp's own file format for "open a tab and run this"; the launcher writes one per file and removes it afterwards.

## Invariants

- A selection always has exactly one active cell, and the active cell is never inside a merged area except as its top-left cell.
- Scrolling with the wheel never changes the selection; moving with the keyboard always keeps the moved corner on screen.
- A stale result is never drawn or saved as if it were current.
- The file on disk changes only on save, and then all at once.
- A formula always reads the same cells before and after rows, columns or sheets change around it, or says `#REF!`.
- A workbook always has at least one visible sheet, and no two sheets share a name, whatever the letter case.

## Lifecycle

Open → edit (each action is one step, undoable) → save (changes written, stale results dropped) → the workbook is the saved file read again, with an empty undo history → edit again.
