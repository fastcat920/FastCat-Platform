package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Test

class GlassGradeTest {
    @Test fun hardwareCapabilities() {
        for (api in 26..30) assertEquals(GlassGrade.Tint, glassGrade(api, true, false, false))
        for (api in 31..32) assertEquals(GlassGrade.Frost, glassGrade(api, true, false, false))
        for (api in 33..37) assertEquals(GlassGrade.Refraction, glassGrade(api, true, false, false))
    }

    @Test fun lowCostFallbackAlwaysWins() {
        for (api in 26..37) {
            assertEquals(GlassGrade.Tint, glassGrade(api, false, false, false))
            assertEquals(GlassGrade.Tint, glassGrade(api, true, true, false))
            assertEquals(GlassGrade.Tint, glassGrade(api, true, false, true))
        }
    }

    @Test fun sampleGridIncludesTheLastPixel() {
        assertEquals(2, rootLensScale(1f))
        assertEquals(2, rootLensScale(2.75f))
        assertEquals(3, rootLensScale(3f))
        assertEquals(3, rootLensScale(4f))
        for (scale in 2..3) for (px in 1..1440) {
            val extent = samplePixels(px, scale) * scale
            assertEquals(true, extent in px until px + scale)
        }
    }

    @Test fun bothGlassEdgesSampleBeforeContentArrives() {
        assertEquals(false, overlapsPanel(68, 960, 8, 54, 6))
        assertEquals(true, overlapsPanel(59, 960, 8, 54, 6))
        assertEquals(true, overlapsPanel(-140, 706, 710, 766, 6))
        assertEquals(false, overlapsPanel(-140, 702, 710, 766, 6))
        assertEquals(true, overlapsPanel(-140, 788, 710, 766, 6))
    }
}
