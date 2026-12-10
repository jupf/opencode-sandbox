package oc

// KeepVisible moves a w×h dialog at x,y just far enough into the work area
// left,top–right,bottom that enough of it stays visible to grab it again:
// the title bar fully below the top edge, at least a third of the width
// (100 px or more) left and right, at least a third of the height (60 px or
// more) above the bottom edge. A dialog pushed halfway out stays where it is.
func KeepVisible(x, y, w, h, left, top, right, bottom int32) (int32, int32) {
	keepW := max(min(w, 100), w/3)
	keepH := max(min(h, 60), h/3)
	x = min(x, right-keepW)
	x = max(x, left-(w-keepW))
	y = min(y, bottom-keepH)
	y = max(y, top)
	return x, y
}
