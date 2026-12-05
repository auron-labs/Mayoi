package main

import (
	"os"
	"slices"

	"mayoi/internal/remote"
	"mayoi/locales"
)

// Go Back and Go Forward: the places the caret left, in the files of a
// window's folder, from one file to another and from column to column.
// Jumps to other places, as Go to Definition, opening a diagnostic and
// following a link of a note, keep the place they leave; so does any way
// the editor with the keyboard comes to show another file, and a move of
// the caret far through one. Vim's ⌃O and ⌃I keep their own list, of the
// places in a file.

// navPlace is a place the caret was: an offset of a file, which the edits
// of its document move while it is open, and the column it was in. A
// note's place has how it showed too: in its Reading view, the offset is
// of the line at its top, as far into it as frac, or markdownEnd at the
// end.
type navPlace struct {
	path string
	at   int
	col  int    // the column's id
	mode string // markdownMode's, "reading" only for a note's Reading view
	frac float32
}

// navHistory are the places jumps left, the oldest first; at is the one
// gone back to, len(places) when none is. seen is the place of the caret
// the frame before, in its document's text of version seenVer, nil once
// the history or a jump kept the place it left.
type navHistory struct {
	places  []*navPlace
	at      int
	seen    *navPlace
	seenVer uint64
}

// navMax is how many places the history keeps.
const navMax = 100

// navJump is how many lines the caret goes through a file, as a click or
// Go to Line far off takes it, for the place it left to be kept; an arrow
// key's move, or an edit's, is not kept.
const navJump = 10

// navHere is the place of the caret in the editor that has the keyboard,
// or of the selection asked of it, nil when it shows no file.
func (a *app) navHere() *navPlace { return a.navAt(a.activeEditor()) }

// navAt is the place editor d shows, nil when it shows no file: its
// caret, or the top of a note's Reading view, which the caret is not in.
func (a *app) navAt(d *editor) *navPlace {
	if d == nil || d.path == "" || d.unread() {
		return nil
	}
	col := a.editorColumn(d)
	if col == nil {
		return nil
	}
	at := d.sel[1]
	if d.pending != nil {
		at = d.pending[1]
	}
	snap := d.buf.Snapshot()
	p := &navPlace{path: d.path, at: min(at, snap.Len()), col: col.id, mode: markdownMode(d)}
	if p.mode != "reading" {
		return p
	}
	m := d.preview.markdown
	switch {
	case m == nil:
		// A preview of another kind, which the text shows the place of.
		p.mode = ""
	case m.lines == 0:
		// Not laid out yet: at the caret's line, which it opened at.
	case m.sync.top == markdownEnd:
		p.at, p.frac = snap.Len(), markdownEnd
	default:
		line := min(int(m.sync.top), snap.LineCount()-1)
		p.at, _ = snap.LineRange(line)
		p.frac = m.sync.top - float32(line)
	}
	return p
}

// navWatch keeps the place the caret was the frame before, once the
// editor with the keyboard shows another file, or its caret went navJump
// lines or more through the same text. It runs once a frame. While no
// file shows, as a terminal has the keyboard, the last place waits.
func (a *app) navWatch() {
	here := a.navHere()
	if here == nil {
		return
	}
	h := &a.nav
	seen, ver := h.seen, h.seenVer
	snap := a.activeEditor().buf.Snapshot()
	h.seen, h.seenVer = here, snap.Version()
	if seen == nil {
		return
	}
	if seen.path == here.path {
		// The Reading view's place is its scroll, which is no jump.
		if ver != h.seenVer || seen.mode == "reading" || here.mode == "reading" || abs(snap.LineAt(min(seen.at, snap.Len()))-snap.LineAt(here.at)) < navJump {
			return
		}
	}
	a.navPush(seen)
}

// navLink follows a link of the note in editor from, as open does, and
// keeps the place it left for Go Back when it lands: in the file at path,
// or at a heading of the note itself, in whichever column.
func (a *app) navLink(from *editor, path string, open func()) {
	p := a.navAt(from)
	open()
	if p == nil {
		return
	}
	if d := a.activeEditor(); sameDocumentPath(path, p.path) || d != nil && sameDocumentPath(d.path, path) {
		a.navPush(p)
		a.nav.seen = nil
	}
}

// navDoc is the document open at a place's file, nil for none.
func (a *app) navDoc(p *navPlace) *document {
	if i := a.docIndex(p.path); i >= 0 {
		return a.docs[i]
	}
	return nil
}

// navTrack has the edits of the document open at p's file move it, or
// stop moving it.
func (a *app) navTrack(p *navPlace, on bool) {
	doc := a.navDoc(p)
	if doc == nil {
		return
	}
	doc.navs = slices.DeleteFunc(doc.navs, func(x *navPlace) bool { return x == p })
	if on {
		doc.navs = append(doc.navs, p)
	}
}

// navSameLine reports whether two places are on one line of a file.
func (a *app) navSameLine(x, y *navPlace) bool {
	if x.path != y.path {
		return false
	}
	doc := a.navDoc(x)
	if doc == nil {
		return x.at == y.at
	}
	snap := doc.buf.Snapshot()
	return snap.LineAt(min(x.at, snap.Len())) == snap.LineAt(min(y.at, snap.Len()))
}

// navPush keeps from in the history, as a jump leaves it: the places gone
// back past go, as in a browser, and one on its line takes its place.
func (a *app) navPush(from *navPlace) {
	h := &a.nav
	h.at = min(h.at, len(h.places))
	gone := slices.Clone(h.places[h.at:])
	keep := h.places[:h.at:h.at]
	if n := len(keep); n > 0 && a.navSameLine(keep[n-1], from) {
		gone = append(gone, keep[n-1])
		keep = keep[:n-1]
	}
	keep = append(keep, from)
	if over := len(keep) - navMax; over > 0 {
		gone = append(gone, keep[:over]...)
		keep = slices.Delete(keep, 0, over)
	}
	for _, p := range gone {
		a.navTrack(p, false)
	}
	a.navTrack(from, true)
	h.places, h.at = keep, len(keep)
}

// navGo goes back through the history by n, as Go Back does, or forward,
// as Go Forward does. A place whose file is gone is passed over, and told
// of.
func (a *app) navGo(n int) {
	h := &a.nav
	for {
		h.at = min(h.at, len(h.places))
		if n < 0 && h.at == len(h.places) {
			// Kept, for Go Forward to come back to; from a tab of no
			// file, the place left for it is gone back to first.
			if cur := a.navHere(); cur != nil {
				a.navPush(cur)
				h.at--
			} else if h.seen != nil {
				a.navPush(h.seen)
				h.seen = nil
			}
		}
		to := h.at + n
		if n == 0 || to < 0 || to >= len(h.places) {
			return
		}
		p := h.places[to]
		if a.navOpen(p) {
			h.at = to
			return
		}
		a.tell(note{message: locales.NavGone(p.path)})
		a.navTrack(p, false)
		h.places = slices.Delete(h.places, to, to+1)
		if n > 0 {
			h.at = to - 1
		} else {
			h.at = to
		}
	}
}

// navOpen shows a place of the history: in its column while that is open
// and not locked, with the caret at it. It reports false when its file is
// gone.
func (a *app) navOpen(p *navPlace) bool {
	if !remote.Is(p.path) {
		if _, err := os.Stat(p.path); err != nil {
			return false
		}
	}
	col := a.fileColumn()
	for _, c := range a.cols {
		if c.id == p.col && !c.locked {
			col = c
		}
	}
	open := func() { a.openFileIn(col, col.active+1, p.path, true) }
	if p.mode == "reading" {
		// Into its Reading view, which a tab showing it keeps.
		open()
	} else {
		a.openText(open)
	}
	d := a.activeEditor()
	if d == nil || d.path != p.path {
		return false
	}
	// A file opened again is a new document, whose edits move it now.
	a.navTrack(p, true)
	a.nav.seen = nil
	d.whenRead(func(ed *editor) {
		snap := ed.buf.Snapshot()
		at := min(p.at, snap.Len())
		if p.mode == "reading" && isMarkdown(ed.document) {
			if ed.preview == nil {
				ed.live = true
				a.setPreview(ed, true)
			}
			if v := ed.preview; v != nil && v.markdown != nil {
				m, place := v.markdown, p.frac
				if place != markdownEnd {
					place += float32(snap.LineAt(at))
				}
				m.sync.want, m.sync.placing, m.sync.tries = place, true, 0
				a.invalidate()
				return
			}
		}
		if live := p.mode == "live"; isMarkdown(ed.document) && ed.live != live {
			a.setLive(ed, live)
		}
		ed.selectRange(at, at, true)
		ed.lightLanding()
	})
	return true
}
