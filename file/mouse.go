package file

import (
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/wx13/sith/file/buffer"
)

const (
	// wheelLines is how many lines one wheel notch scrolls.
	wheelLines = 3
	// multiClickTime is the max time between clicks of a double/triple click.
	multiClickTime = 400 * time.Millisecond
)

// mouseState tracks the mouse selection and click history. Selection
// positions are buffer coordinates (row, char index), so the selection
// stays put when the view scrolls.
type mouseState struct {
	dragging bool
	active   bool // true when there is a non-empty selection

	anchorRow, anchorCol int
	endRow, endCol       int

	lastClick  time.Time
	lastRow    int
	lastCol    int
	clickCount int
}

// ClearSelection removes any mouse selection.
func (file *File) ClearSelection() {
	file.mouse.active = false
	file.mouse.dragging = false
}

// HasSelection reports whether a mouse selection is showing.
func (file *File) HasSelection() bool {
	return file.mouse.active
}

// selectionBounds returns the selection start and end in document order.
func (file *File) selectionBounds() (r0, c0, r1, c1 int) {
	m := file.mouse
	r0, c0, r1, c1 = m.anchorRow, m.anchorCol, m.endRow, m.endCol
	if r1 < r0 || (r1 == r0 && c1 < c0) {
		r0, c0, r1, c1 = r1, c1, r0, c0
	}
	return
}

// SelectedText returns the text of the current selection, taken from the
// buffer. It therefore never contains gutter characters or tab expansion.
func (file *File) SelectedText() string {
	if !file.mouse.active {
		return ""
	}
	r0, c0, r1, c1 := file.selectionBounds()
	lines := []string{}
	for row := r0; row <= r1; row++ {
		chars := file.rowChars(row)
		start, end := 0, len(chars)
		if row == r0 {
			start = min(c0, len(chars))
		}
		if row == r1 {
			end = min(c1, len(chars))
		}
		if end < start {
			end = start
		}
		lines = append(lines, string(chars[start:end]))
	}
	return strings.Join(lines, "\n")
}

// rowChars returns the characters of a buffer row.
func (file *File) rowChars(row int) []rune {
	line := file.buffer.GetRowDirect(row)
	return line.Chars()
}

// DeleteSelection removes the selected text from the buffer and leaves the
// cursor where the text began. It returns false if nothing was selected.
func (file *File) DeleteSelection() bool {
	if !file.mouse.active {
		return false
	}
	r0, c0, r1, c1 := file.selectionBounds()
	file.ClearSelection()

	head := file.rowChars(r0)
	tail := file.rowChars(r1)
	c0 = min(c0, len(head))
	c1 = min(c1, len(tail))
	merged := string(head[:c0]) + string(tail[c1:])

	file.InvalidateSyntaxCache(r0)
	file.buffer.ReplaceLines([]buffer.Line{buffer.MakeLine(merged)}, r0, r1)
	file.moveCursorTo(r0, c0)
	file.Snapshot()
	return true
}

// cursorColFromSelection replaces the cursors with a column of cursors, one
// on each selected row, at the column where the selection starts. A final
// row that is only touched at column 0 is not really selected, so it is
// skipped. Rows shorter than the column get a cursor at their end.
func (file *File) cursorColFromSelection() {
	r0, c0, r1, c1 := file.selectionBounds()
	if r1 > r0 && c1 == 0 {
		r1--
	}
	file.ClearSelection()
	file.MultiCursor.SetColumnRange(r0, r1, c0)
	for idx := range file.MultiCursor.Cursors() {
		file.enforceColBounds(idx)
	}
}

// runeWidth returns the number of screen cells a buffer character occupies.
func (file *File) runeWidth(c rune) int {
	if c == '\t' {
		return file.tabWidth
	}
	_, w := file.screen.PrintableRune(c)
	if w < 0 {
		return 0
	}
	return w
}

// dispCol converts a character index into a display column.
func (file *File) dispCol(chars []rune, idx int) int {
	w := 0
	for i := 0; i < idx && i < len(chars); i++ {
		w += file.runeWidth(chars[i])
	}
	return w
}

// charIndex converts a display column into a character index. Display
// columns past the end of the line map to the line length.
func (file *File) charIndex(chars []rune, disp int) int {
	w := 0
	for i, c := range chars {
		w += file.runeWidth(c)
		if disp < w {
			return i
		}
	}
	return len(chars)
}

// posFromScreen converts terminal cell coordinates into a buffer position.
func (file *File) posFromScreen(x, y int) (row, col int) {
	_, rows := file.screen.Size()
	if y > rows-2 {
		y = rows - 2
	}
	if y < 0 {
		y = 0
	}
	row = y + file.rowOffset
	if row >= file.buffer.Length() {
		row = file.buffer.Length() - 1
	}
	if row < 0 {
		row = 0
	}
	disp := x - file.screen.GutterWidth() + file.colOffset
	if disp < 0 {
		disp = 0
	}
	col = file.charIndex(file.rowChars(row), disp)
	return
}

// moveCursorTo places the (single) cursor at a buffer position.
func (file *File) moveCursorTo(row, col int) {
	file.MultiCursor.Clear()
	file.MultiCursor.Set(row, col, col)
	file.enforceRowBounds()
	file.enforceColBounds()
}

// HandleMouse processes a mouse event. When the event completes a selection,
// the selected text is returned so the caller can put it on the clipboard.
func (file *File) HandleMouse(ev *tcell.EventMouse) string {
	x, y := ev.Position()
	btns := ev.Buttons()

	switch {
	case btns&tcell.WheelUp != 0:
		file.WheelScroll(-wheelLines)
		return ""
	case btns&tcell.WheelDown != 0:
		file.WheelScroll(wheelLines)
		return ""
	}

	_, rows := file.screen.Size()
	pressed := btns&tcell.Button1 != 0
	m := &file.mouse

	switch {
	case pressed && !m.dragging:
		if y >= rows-1 {
			return "" // status line
		}
		return file.mouseDown(x, y)
	case pressed && m.dragging:
		file.mouseDrag(x, y, rows)
	case !pressed && m.dragging:
		m.dragging = false
		if m.active {
			return file.SelectedText()
		}
	}
	return ""
}

// mouseDown handles a primary-button press: click to position, double-click
// to select a word, triple-click to select a line.
func (file *File) mouseDown(x, y int) string {
	m := &file.mouse
	row, col := file.posFromScreen(x, y)

	now := time.Now()
	if now.Sub(m.lastClick) < multiClickTime && row == m.lastRow && col == m.lastCol {
		m.clickCount++
	} else {
		m.clickCount = 1
	}
	m.lastClick, m.lastRow, m.lastCol = now, row, col

	file.ClearSelection()
	chars := file.rowChars(row)
	switch {
	case m.clickCount == 2:
		line := file.buffer.GetRowDirect(row)
		start, end := line.WordBounds(col)
		end = min(end+1, len(chars))
		m.anchorRow, m.anchorCol, m.endRow, m.endCol = row, start, row, end
		m.active = end > start
		file.moveCursorTo(row, end)
	case m.clickCount >= 3:
		m.anchorRow, m.anchorCol, m.endRow, m.endCol = row, 0, row, len(chars)
		m.active = len(chars) > 0
		file.moveCursorTo(row, len(chars))
	default:
		m.anchorRow, m.anchorCol, m.endRow, m.endCol = row, col, row, col
		file.moveCursorTo(row, col)
		m.dragging = true
		return ""
	}
	return file.SelectedText()
}

// mouseDrag extends the selection to the dragged position, scrolling when
// the pointer is pushed against the top or bottom of the window.
func (file *File) mouseDrag(x, y, rows int) {
	m := &file.mouse
	if y <= 0 && file.rowOffset > 0 {
		file.rowOffset--
	} else if y >= rows-1 && file.rowOffset < file.buffer.Length()-1 {
		file.rowOffset++
	}
	row, col := file.posFromScreen(x, y)
	m.endRow, m.endCol = row, col
	m.active = m.endRow != m.anchorRow || m.endCol != m.anchorCol
	file.moveCursorTo(row, col)
}

// WheelScroll scrolls the view by n rows (negative is up). The cursor is
// pulled along if it would otherwise leave the visible area.
func (file *File) WheelScroll(n int) {
	_, rows := file.screen.Size()
	nRows := rows - 1
	length := file.buffer.Length()

	file.rowOffset += n
	if file.rowOffset > length-1 {
		file.rowOffset = length - 1
	}
	if file.rowOffset < 0 {
		file.rowOffset = 0
	}

	top := file.rowOffset
	bottom := min(top+nRows-2, length-1)
	if bottom < top {
		bottom = top
	}
	row, _, colwant := file.MultiCursor.GetCursorRCC(0)
	switch {
	case row < top:
		row = top
	case row > bottom:
		row = bottom
	default:
		return
	}
	file.MultiCursor.SetCursor(0, row, colwant, colwant)
	file.enforceRowBounds(0)
	file.enforceColBounds(0)
}

// highlightSelection draws the selection in reverse video.
func (file *File) highlightSelection(rows, cols int) {
	if !file.mouse.active {
		return
	}
	r0, c0, r1, c1 := file.selectionBounds()
	for row := max(r0, file.rowOffset); row <= r1 && row-file.rowOffset < rows; row++ {
		chars := file.rowChars(row)
		start, end := 0, len(chars)
		if row == r0 {
			start = min(c0, len(chars))
		}
		if row == r1 {
			end = min(c1, len(chars))
		}
		d0 := file.dispCol(chars, start)
		d1 := file.dispCol(chars, end) - 1
		if row < r1 {
			d1++ // also mark the newline
		}
		d0 -= file.colOffset
		d1 -= file.colOffset
		d0 = max(d0, 0)
		d1 = min(d1, cols-1)
		if d1 < d0 {
			continue
		}
		screenRow := row - file.rowOffset
		file.screen.HighlightRange(screenRow, screenRow, d0, d1)
	}
}
