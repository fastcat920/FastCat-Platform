package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class ActionButtonTest {
    @Test fun roundedActionDoesNotChangeCardGeometry() {
        assertEquals(26, PANEL_RADIUS_DP)
        assertEquals(48, FCLayout.action)
        assertEquals(48, FCLayout.touch)
        assertEquals(40, FCLayout.medium)
        assertEquals(24, actionCorner(FCLayout.action))
        assertEquals(20, actionCorner(FCLayout.medium))
        assertEquals(16, actionCorner(FCLayout.small))
    }

    @Test fun radiusNeverExceedsHalfAButton() {
        for (height in 1..96) assertTrue(2 * actionCorner(height) <= height)
        assertEquals(24, actionCorner(96))
    }
}
