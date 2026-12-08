package delivery

// DragGesture 不吞系统按键；只有按住指定键并真正拖动时才展开成员，普通多选不触发。
type DragGesture struct {
	pressed, visible bool
	x, y             int32
	cancelled        bool
}

func (g *DragGesture) Step(pressed, modifier, escape bool, x, y, threshold int32) (show, hide bool) {
	if escape {
		g.cancelled = true
		if g.visible {
			g.visible = false
			hide = true
		}
	}
	if !pressed {
		g.pressed = false
		g.cancelled = false
		if g.visible {
			g.visible = false
			hide = true
		}
		return
	}
	if !g.pressed {
		g.pressed = true
		g.x = x
		g.y = y
	}
	if g.cancelled {
		return
	}
	if !g.visible && modifier && (abs(x-g.x) >= threshold || abs(y-g.y) >= threshold) {
		g.visible = true
		show = true
	}
	return
}
func abs(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}
