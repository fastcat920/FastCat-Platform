package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class DetailMotionTest {
    @Test fun slowFirstLayoutCannotSkipTheAnimation() {
        assertEquals(0f, detailStep(55f, true), .001f)
        assertEquals(18f, detailStep(55f, false), .001f)
        assertEquals(8.33f, detailStep(8.33f, true), .001f)
        assertEquals(0f, detailStep(-1f, false), .001f)
    }

    @Test fun flutterFullWidthPushAndParallax() {
        assertEquals(0f, detailEase(-.1f), .001f)
        assertEquals(300L, DETAIL_MS)
        assertEquals(.541f, detailEase(.198f), .001f)
        assertEquals(0f, detailBehind(0f), .001f)
        assertEquals(1f / 3f, detailBehind(1f), .001f)
        for (i in 1..100) assertTrue(detailEase(i / 100f) >= detailEase((i - 1) / 100f))
        assertEquals(1f, detailEase(1.1f), .001f)
    }

    @Test fun shortDragCancelsAndReverseFlingRestoresThePage() {
        assertFalse(commitDetailBack(.12f, 0f))
        assertTrue(commitDetailBack(.42f, 0f))
        assertFalse(commitDetailBack(.58f, -950f))
        assertTrue(commitDetailBack(.15f, 1100f))
        assertFalse(commitDetailBack(.01f, 1100f))
    }
}
