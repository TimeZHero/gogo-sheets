# gogo-sheets

Open and edit Excel spreadsheets (`.xlsx`) in the terminal. It looks like a web spreadsheet: formula bar, lettered columns, numbered rows, sheet tabs, and a mouse that works.

One binary, no dependencies.

## Install

Needs [Go](https://go.dev/dl/) 1.27 or newer.

```bash
go install github.com/TimeZHero/gogo-sheets@latest
```

```bash
gogo-sheets install
```

The first command puts the `gogo-sheets` binary in `~/go/bin` (add it to your `PATH` if `gogo-sheets` is not found). Run it again to update.

The second is for macOS: it creates `~/Applications/GogoSheets.app` so spreadsheets open with a double-click. Then, once: select any `.xlsx` in Finder, press `Cmd+I`, choose GogoSheets under "Open with" and click "Change All".

Spreadsheets open in the terminal you ran `install` from. To pick another, name it:

```bash
gogo-sheets install Warp
```

Warp is opened through its own links, so the file lands in a new tab of the open window with its name as the title; any other terminal that runs a `.command` file handed to it works too (Terminal, iTerm and Ghostty accept such files; not tested). Run `install` again if you move the binary.

## Use

```bash
gogo-sheets report.xlsx
```

No spreadsheet at hand? `gogo-sheets sample demo.xlsx` writes a demonstration one.

| To | Do |
|---|---|
| Move | Arrows, `Tab`, `Page Up` / `Page Down`, `Home` / `End`, or click |
| Select a range | Drag, `Shift` + arrows or `Shift` + click; click a row number or column letter for the whole row or column |
| Edit a cell | Just type, or `Enter` / `F2` / double-click to change what is there |
| Finish an edit | `Enter` or `Tab` stores it, `Esc` gives up |
| Clear cells | `Delete` or `Backspace` |
| Paste | Fills cells from the active one: tabs are columns, line breaks are rows |
| Insert or delete rows and columns | Right-click, or `Ctrl+O`; it acts on the selection |
| Switch sheet | Click a tab, or `Ctrl+Page Up` / `Ctrl+Page Down` |
| Add, rename, delete a sheet | `+` after the tabs, double-click a tab, right-click a tab |
| Resize a column | Drag the divider in the column header |
| Scroll | Wheel, or drag the scrollbars on the right and at the bottom (click the track to jump). `Shift` + wheel or a sideways swipe goes sideways where the terminal passes it on; Warp does not |
| Undo / redo | `Ctrl+Z` / `Ctrl+Y` |
| Save | `Ctrl+S` |
| Quit | `Ctrl+Q` or `Ctrl+C`; with unsaved changes, press twice |

`•` after the file name means unsaved changes.

## Good to know

- **Saving is safe.** Only what you changed is rewritten; charts, borders and everything else gogo-sheets does not show are copied untouched. The new file is checked before it replaces the original, and the save is refused if another program changed the file meanwhile.
- **Formulas are not calculated.** The result stored in the file is shown. When you change a cell a formula reads, its result is drawn muted, and removed on save so Excel or Google Sheets recalculate it. Formula cells cannot be edited.
- **Formulas follow their cells.** Inserting rows turns `B3+B4` into `B5+B6`; a deleted cell or sheet leaves `#REF!`.
- **Some sheets refuse row and column changes.** When a sheet has conditional formatting, filters, tables, charts or comments, or the workbook has named ranges or pivot tables, gogo-sheets could not keep them pointing at the right cells, so it says no and tells you why.
- **Undo stops at a save.**
- **Cells keep their format.** `0.5` typed into a percent cell shows as `50.00%`. Start with `'` to force text.

Options: `-colors auto|truecolor|256`, `-log <file>` (the log never holds file names or cell contents).

## TODO

Not supported yet:

- [ ] Calculating formulas, editing formula cells, typing new formulas
- [ ] Row and column changes on sheets with conditional formatting, data validation, filters, tables, links, charts, images or comments, and in workbooks with named ranges, pivot tables or array formulas
- [ ] Deleting a sheet that has charts, comments, tables or links attached
- [ ] Reordering, hiding and duplicating sheets; moving rows and columns
- [ ] Undo across a save
- [ ] Changing formatting: bold, colours, alignment, number formats, saved column widths
- [ ] Typing dates and times (a date cell is edited as its day number)
- [ ] Copy and cut, fill down, find and replace, sorting and filtering
- [ ] New spreadsheet and "save as"
- [ ] Borders, row heights, wrapped text, frozen and hidden rows and columns
- [ ] Showing charts, images and comments (they are kept in the file)
- [ ] Number formats in the file's locale (everything is shown the English way)
- [ ] `.xls`, `.csv`, `.ods`, password-protected workbooks
- [ ] Windows
- [ ] Downloadable release binaries

## Development

```bash
go test ./...
```

- `internal/workbook`: reads, edits and saves the `.xlsx`
- `internal/terminal`: keys, mouse and painting the screen
- `internal/viewer`: the spreadsheet layout, editor, menu and undo
- `internal/appbundle`: builds `GogoSheets.app`
- `internal/sample`: the demonstration workbook, also the test data
