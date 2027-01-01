package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Test

class PageMotionTest {
    @Test fun firstLayoutAndRefreshDoNotAnimate() {
        assertEquals(0, tabTravel(-1, 1, 1080, false))
        assertEquals(0, tabTravel(2, 2, 1080, false))
        assertEquals(0, tabTravel(2, 1, 0, false))
    }

    @Test fun travelOneScreenEvenAcrossHiddenTabs() {
        assertEquals(1080, tabTravel(0, 3, 1080, false))
        assertEquals(-1080, tabTravel(3, 0, 1080, false))
        assertEquals(-1080, tabTravel(0, 1, 1080, true))
        assertEquals(1080, tabTravel(1, 0, 1080, true))
    }
}
