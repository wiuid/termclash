package tui

// hitbox is one clickable rectangle in terminal cell coordinates (0-based x/y).
// Regions are rebuilt on every render from the same layout that produced the
// frame, so mouse hits cannot drift from what is visible.
type hitbox struct {
	id      string
	x, y    int
	w, h    int
	onClick func(*app)
}

func (a *app) clearHitboxes() {
	a.hitboxes = a.hitboxes[:0]
	a.pendingHits = a.pendingHits[:0]
}

// addHitbox registers an absolute screen region (used by page and sidebar
// views). Hitboxes registered later win when regions overlap.
func (a *app) addHitbox(id string, x, y, w, h int, fn func(*app)) {
	if fn == nil || w <= 0 || h <= 0 {
		return
	}
	a.hitboxes = append(a.hitboxes, hitbox{id: id, x: x, y: y, w: w, h: h, onClick: fn})
}

// addPendingHit registers a modal region relative to the modal box's top-left
// corner. renderModal shifts pending hits to absolute coordinates after it
// knows where the box will be centred.
func (a *app) addPendingHit(id string, x, y, w, h int, fn func(*app)) {
	if fn == nil || w <= 0 || h <= 0 {
		return
	}
	a.pendingHits = append(a.pendingHits, hitbox{id: id, x: x, y: y, w: w, h: h, onClick: fn})
}

func hitboxContains(h hitbox, x, y int) bool {
	return x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h
}

func (a *app) hitboxByID(id string) *hitbox {
	for i := range a.hitboxes {
		if a.hitboxes[i].id == id {
			return &a.hitboxes[i]
		}
	}
	return nil
}

// handleMouse handles SGR mouse press events. Mouse support is intentionally
// additive to the keyboard: clicks select and navigate, dialogs have clickable
// buttons, and every operation stays available from the keyboard. Wheel and
// right/middle button events are ignored in 0.1.
func (a *app) handleMouse(k keyEvent) {
	if k.mouseRelease || k.mouseButton != 0 {
		return
	}
	if a.busy {
		return
	}
	// Iterate backwards: modal hits are appended after any view hits and win
	// over overlapping regions.
	for i := len(a.hitboxes) - 1; i >= 0; i-- {
		hb := a.hitboxes[i]
		if hitboxContains(hb, k.mouseX, k.mouseY) {
			hb.onClick(a)
			return
		}
	}
}
