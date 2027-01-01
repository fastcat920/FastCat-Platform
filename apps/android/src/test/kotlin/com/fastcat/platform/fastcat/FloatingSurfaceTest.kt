package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class FloatingSurfaceTest {
    @Test fun chatTargetsStayAlignedWithComposer() {
        assertEquals(2, CHAT_GLASS_INSET_DP)
        assertEquals(FCLayout.touch, 2 * (CHAT_GLASS_RADIUS_DP + CHAT_GLASS_INSET_DP))
        assertEquals(FCLayout.icon, 2 * CHAT_GLASS_RADIUS_DP)
    }

    @Test fun windowBlurAlwaysHasAnOpaqueFallback() {
        assertEquals(0, sheetBlur(30, true, false, false))
        assertEquals(0, sheetBlur(33, false, false, false))
        assertEquals(0, sheetBlur(33, true, false, true))
        assertEquals(0, sheetBlur(35, true, true, false))
        assertEquals(50, sheetBlur(31, true, false, false))
    }
}
