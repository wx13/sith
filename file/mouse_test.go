package file_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/wx13/sith/config"
	"github.com/wx13/sith/file"
	"github.com/wx13/sith/terminal"
)

// newMouseFile makes a file on a 40x10 simulation screen (gutter is 2 cols).
func newMouseFile(t *testing.T, text string) *file.File {
	t.Helper()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	sim.SetSize(40, 10)
	t.Cleanup(sim.Fini)
	screen := terminal.NewScreenFromTcell(sim)

	var wg sync.WaitGroup
	wg.Add(1)
	f := file.NewFile("", make(chan struct{}, 1), screen, config.CreateConfig(), &wg)
	wg.Wait()
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			f.Newline()
		}
		f.InsertStr(line)
	}
	f.CursorGoTo(0, 0)
	return f
}

func mouse(x, y int, b tcell.ButtonMask) *tcell.EventMouse {
	return tcell.NewEventMouse(x, y, b, tcell.ModNone)
}

// drag simulates press at (x0,y0), drag to (x1,y1), release. It returns
// the text reported on release.
func drag(f *file.File, x0, y0, x1, y1 int) string {
	f.HandleMouse(mouse(x0, y0, tcell.Button1))
	f.HandleMouse(mouse(x1, y1, tcell.Button1))
	return f.HandleMouse(mouse(x1, y1, tcell.ButtonNone))
}

func TestSelectionExcludesGutter(t *testing.T) {
	f := newMouseFile(t, "    indented code\nsecond line\nthird")
	// Gutter is 2 wide, so text column 4 is screen x=6. Drag across
	// "indented code" and into the next line.
	got := drag(f, 6, 0, 4, 1)
	want := "indented code\nse"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !f.HasSelection() {
		t.Error("expected selection to remain highlighted")
	}
	f.ClearSelection()
	if f.HasSelection() {
		t.Error("selection should be cleared")
	}
}

func TestSelectionBackwardsAndPastEnd(t *testing.T) {
	f := newMouseFile(t, "abc\ndef")
	// Drag from far right of line 1 back to x of 'b' on line 0.
	got := drag(f, 30, 1, 3, 0)
	if got != "bc\ndef" {
		t.Errorf("got %q", got)
	}
}

func TestClickPositionsCursor(t *testing.T) {
	f := newMouseFile(t, "hello world\nsecond")
	f.HandleMouse(mouse(2+4, 0, tcell.Button1))
	got := f.HandleMouse(mouse(2+4, 0, tcell.ButtonNone))
	if got != "" {
		t.Errorf("plain click should not copy, got %q", got)
	}
	if r, c := f.GetRowCol(0); r != 0 || c != 4 {
		t.Errorf("cursor at %d,%d; want 0,4", r, c)
	}
	// Click past the end of a line clamps to line end.
	f.HandleMouse(mouse(35, 1, tcell.Button1))
	f.HandleMouse(mouse(35, 1, tcell.ButtonNone))
	if r, c := f.GetRowCol(0); r != 1 || c != 6 {
		t.Errorf("cursor at %d,%d; want 1,6", r, c)
	}
}

func TestClickOnTabUsesDisplayWidth(t *testing.T) {
	f := newMouseFile(t, "\tx")
	// Tab width defaults to 4: 'x' sits at display col 4 => screen x 6.
	f.HandleMouse(mouse(6, 0, tcell.Button1))
	f.HandleMouse(mouse(6, 0, tcell.ButtonNone))
	if _, c := f.GetRowCol(0); c != 1 {
		t.Errorf("cursor col %d; want 1", c)
	}
}

func TestDoubleAndTripleClick(t *testing.T) {
	f := newMouseFile(t, "foo bar_baz qux")
	click := func() string {
		got := f.HandleMouse(mouse(2+5, 0, tcell.Button1))
		f.HandleMouse(mouse(2+5, 0, tcell.ButtonNone))
		return got
	}
	if got := click(); got != "" {
		t.Errorf("single click copied %q", got)
	}
	if got := click(); got != "bar" && got != "bar_baz" {
		t.Errorf("double click got %q", got)
	}
	if got := click(); got != "foo bar_baz qux" {
		t.Errorf("triple click got %q", got)
	}
	time.Sleep(450 * time.Millisecond)
	if got := click(); got != "" {
		t.Errorf("click after timeout should be single, got %q", got)
	}
}

func TestWheelScroll(t *testing.T) {
	text := ""
	for i := 0; i < 50; i++ {
		text += "line\n"
	}
	f := newMouseFile(t, text)
	f.WheelScroll(3)
	// Cursor was on row 0; it must be pulled into the new view.
	if r, _ := f.GetRowCol(0); r != 3 {
		t.Errorf("cursor row %d after scroll down; want 3", r)
	}
	f.WheelScroll(-100)
	if r, _ := f.GetRowCol(0); r != 3 {
		t.Errorf("cursor should stay put when still visible, got %d", r)
	}
	f.WheelScroll(1000)
	if r, _ := f.GetRowCol(0); r < 0 || r >= 51 {
		t.Errorf("cursor row out of bounds: %d", r)
	}
}

func TestWheelEvent(t *testing.T) {
	text := ""
	for i := 0; i < 50; i++ {
		text += "line\n"
	}
	f := newMouseFile(t, text)
	f.HandleMouse(mouse(5, 5, tcell.WheelDown))
	if r, _ := f.GetRowCol(0); r != 3 {
		t.Errorf("wheel down: cursor row %d; want 3", r)
	}
}

func TestStatusLineClickIgnored(t *testing.T) {
	f := newMouseFile(t, "abc\ndef")
	f.HandleMouse(mouse(5, 9, tcell.Button1))
	f.HandleMouse(mouse(5, 9, tcell.ButtonNone))
	if r, c := f.GetRowCol(0); r != 0 || c != 0 {
		t.Errorf("status-line click moved cursor to %d,%d", r, c)
	}
}

func TestDeleteSelection(t *testing.T) {
	f := newMouseFile(t, "hello world\nsecond line\nthird")
	// Select "world\nsecond".
	drag(f, 2+6, 0, 2+6, 1)
	if !f.DeleteSelection() {
		t.Fatal("expected a selection to delete")
	}
	CheckBuffer(t, f, "hello  line\nthird", "DeleteSelection")
	if r, c := f.GetRowCol(0); r != 0 || c != 6 {
		t.Errorf("cursor at %d,%d; want 0,6", r, c)
	}
	if f.HasSelection() {
		t.Error("selection should be cleared")
	}
	if f.DeleteSelection() {
		t.Error("nothing left to delete")
	}
}

func TestDeleteSelectionWithinLine(t *testing.T) {
	f := newMouseFile(t, "abcdef")
	drag(f, 2+4, 0, 2+1, 0) // backwards: selects "bcd"
	f.DeleteSelection()
	CheckBuffer(t, f, "aef", "DeleteSelection within line")
}

func TestColumnCursorsFromSelection(t *testing.T) {
	f := newMouseFile(t, "  one\nab\n  three\n  four")
	// Select from row 0 col 2 to row 2 col 4.
	drag(f, 2+2, 0, 2+4, 2)
	f.AddCursorCol()
	if f.HasSelection() {
		t.Error("selection should be consumed")
	}
	want := map[int][]int{0: {2}, 1: {2}, 2: {2}}
	got := f.GetRowsCols()
	if len(got) != len(want) {
		t.Fatalf("got cursors %v; want %v", got, want)
	}
	for row, cols := range want {
		if len(got[row]) != 1 || got[row][0] != cols[0] {
			t.Errorf("row %d: got %v; want %v", row, got[row], cols)
		}
	}
	// Typing now inserts on every row.
	f.InsertStr(">")
	CheckBuffer(t, f, "  >one\nab>\n  >three\n  four", "column insert")
}

func TestColumnCursorsSkipsUntouchedLastRow(t *testing.T) {
	f := newMouseFile(t, "aaa\nbbb\nccc")
	// Drag from (row 0, col 1) to the very start of row 2.
	drag(f, 2+1, 0, 2+0, 2)
	f.AddCursorCol()
	if got := f.GetRowsCols(); len(got) != 2 || got[2] != nil {
		t.Errorf("expected cursors on rows 0-1 only, got %v", got)
	}
}
