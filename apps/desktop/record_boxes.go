package main

// Win32 uses the same row tree as GTK. Compute the rectangles once using
// the target window's DPI and native text measurements, then reuse them when
// WM_DRAWITEM arrives or when only the scroll offset has changed.
type recordBox struct {
	part                recordPart
	x, y, width, height int
	children            []recordBox
}
type recordSizer struct {
	px      func(int) int
	measure func(recordPart, int) (int, int)
}

func (s recordSizer) layout(n recordPart, limit int, stretch bool) recordBox {
	b := recordBox{part: n}
	px := min(s.px(n.px), max(0, (limit-1)/2))
	py := s.px(n.py)
	avail := max(1, limit-px*2)
	gap := s.px(n.gap)
	switch n.kind {
	case "text":
		b.width, b.height = s.measure(n, avail)
	case "icon":
		b.width = min(avail, s.px(n.font))
		b.height = b.width
	case "divider":
		b.width, b.height = avail, max(1, s.px(1))
	case "column":
		for i, part := range n.children {
			child := s.layout(part, avail, part.grow)
			if i != 0 {
				b.height += gap
			}
			child.y = b.height
			b.width = max(b.width, child.width)
			b.height += child.height
			b.children = append(b.children, child)
		}
	default:
		count := len(n.children)
		if count == 0 {
			break
		}
		gap = min(gap, max(0, (avail-count)/max(1, count-1)))
		left := max(count, avail-(count-1)*gap)
		flexible := 0
		b.children = make([]recordBox, count)
		for i, part := range n.children {
			if part.grow || n.equal {
				flexible++
				continue
			}
			child := s.layout(part, left, false)
			b.children[i] = child
			left -= child.width
		}
		// Reflow order totals together on compact screens. Never split the currency
		// or let a long plan name squeeze the total down to one digit per line.
		if n.kind == "order" && count == 3 && left < avail/2 {
			trailing := recordRow(n.gap, n.children[1], n.children[2]).aligned("end")
			return s.layout(recordColumn(n.gap, n.children[0], trailing), limit, true)
		}
		if left < flexible {
			left = avail - (count-1)*gap
			for i, part := range n.children {
				slot := max(1, left/(count-i))
				b.children[i] = s.layout(part, slot, part.grow)
				left -= b.children[i].width
			}
			flexible = 0
		}
		for i, part := range n.children {
			if flexible > 0 && (part.grow || n.equal) {
				slot := max(1, left/flexible)
				b.children[i] = s.layout(part, slot, true)
				left -= slot
				flexible--
			}
			c := &b.children[i]
			if i > 0 {
				b.width += gap
			}
			c.x = b.width
			b.width += c.width
			b.height = max(b.height, c.height)
		}
	}
	innerH := b.height
	b.width = min(max(1, limit), max(b.width+2*px, s.px(n.minW)))
	if stretch {
		b.width = max(1, limit)
	}
	b.height = max(b.height+2*py, s.px(n.minH))
	for i := range b.children {
		c := &b.children[i]
		if n.kind == "column" {
			c.y += (b.height - innerH) / 2
			switch c.part.align {
			case "end":
				c.x = b.width - px - c.width
			case "center":
				c.x = (b.width - c.width) / 2
			default:
				c.x = px
			}
		} else {
			c.x += px
			if n.top && c.part.icon != "chevron_right" {
				c.y = py
			} else {
				c.y = (b.height - c.height) / 2
			}
		}
	}
	return b
}
