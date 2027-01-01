package main

// Measure in native units (GTK logical pixels, or DPI-adjusted Win32 pixels).
// Compute columns before capping their width, keeping short rows aligned.
type planGrid struct{ columns, card, offset int }

func fitPlans(space, count, minimum, maximum, gap int) planGrid {
	if space < 1 || count < 1 {
		return planGrid{}
	}
	n := min(count, max(1, (space+gap)/(minimum+gap)))
	width := min(maximum, (space-(n-1)*gap)/n)
	return planGrid{n, width, (space - n*width - (n-1)*gap) / 2}
}

func textPercent(percent int) int {
	if percent <= 0 {
		return 100
	}
	return min(percent, fcTextPercent)
}
