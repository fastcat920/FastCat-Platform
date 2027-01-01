package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class NavigationTest {
    @Test fun heroTabGeometry() {
        assertEquals(FCLayout.touch, NAV_BODY_DP - 2 * NAV_INNER_DP)
        assertEquals(72, NAV_BODY_DP + 2 * NAV_MARGIN_DP)
        assertTrue(NAV_FADE_DP < NAV_BODY_DP + 2 * NAV_MARGIN_DP)
    }

    @Test fun overscanCompensatesForSmallInsetsAndNeverDisappears() {
        assertEquals(48, listOverscan(0, 8, 48))
        assertEquals(24, listOverscan(24, 8, 48))
        assertEquals(8, listOverscan(40, 8, 48))
        assertEquals(8, listOverscan(96, 8, 48))
    }

    @Test fun bottomIsIndependentOfUpperEdge() {
        val stops = bottomProtection(0xfff2f2f2.toInt())
        assertEquals(listOf(0, 85, 157, 207), stops.map { it ushr 24 })
        assertTrue(stops.all { it and 0xffffff == 0xf2f2f2 })
    }

    @Test fun springGetsToDestinationWithoutMovingOffscreen() {
        assertEquals(0f, selectorSpring(0f))
        assertEquals(1f, selectorSpring(1f))
        val path = (0..100).map { selectorSpring(it/100f) }
        assertTrue(path.max() in 1f..1.04f)
        assertTrue(path[10] < path[20] && path[20] < path[30])
        assertTrue(path[99] in 0.999f..1.001f)
    }

    @Test fun reducedTitleSampleFollowsTheListEvenOnReverseScroll() {
        for (y in -400..400) {
            val offset = titleSampleOffset(y)
            assertTrue(offset in -2..2)
            assertEquals(0, (offset + y) % TITLE_SAMPLE)
        }
        for (density in listOf(.75f, 1f, 2f, 3.25f, 4f)) {
            val radius = titleSampleRadius(density)
            assertTrue(radius > 0f)
            assertEquals(.57735f * 7f * density + .5f, (.57735f * radius + .5f) * 5, .001f)
        }
    }

    @Test fun titleSwitchesOnlyAcrossTheBoundary() {
        assertFalse(titleCovered(100, 88))
        assertFalse(titleCovered(88, 88))
        assertTrue(titleCovered(87, 88))
        assertTrue(titleCovered(-250, 88))
        assertEquals(420L, TITLE_TRANSITION_MS)
    }

    @Test fun titleMaskAndTintHaveIndependentRangesAndOpacity() {
        assertEquals(listOf(32, 56, 48), listOf(TITLE_MASK_DP, TITLE_TINT_DP, TITLE_FALLBACK_DP))
        for (peak in listOf(255, 160, 210)) {
            val stops = titleProtection(0xff101010.toInt(), peak) { it }
            assertEquals(8, stops.size)
            assertTrue(stops.all { it and 0xffffff == 0x101010 })
            val alphas = stops.map { it ushr 24 }
            assertEquals(peak, alphas.first())
            assertEquals(0, alphas.last())
            assertTrue(alphas.zipWithNext().all { (a, b) -> a > b })
        }
    }

    @Test fun singleAndGroupedButtonsKeepTheSameDiameterAndTouchArea() {
        assertEquals(46, TOOL_PILL_DP)
        assertTrue(TOOL_PILL_DP <= FCLayout.touch)
        assertEquals(0, (FCLayout.touch - TOOL_PILL_DP) % 2)
    }

    @Test fun badgeTracksSymbolInsteadOfTabEdge() {
        assertEquals(20f, tabBadgeOffset(80, 22, 18))
        assertEquals(20f, tabBadgeOffset(160, 22, 18))
        assertEquals(26f, tabBadgeOffset(74, 22, 30))
        assertEquals(22f, tabBadgeOffset(48, 22, 30))
    }
}
