package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class TabOverviewTest {
    @Test fun repeatedSwitchesShareOneRequest() {
        val gate = TabOverview()
        assertTrue(gate.begin(0))
        repeat(100) { assertFalse(gate.begin(100_000L + it)) }
        gate.finish(101_000, true)
        assertFalse(gate.begin(115_999))
        assertTrue(gate.begin(116_000))
    }

    @Test fun failedReadBacksOffAndDoesNotShortenExplicitRefresh() {
        val gate = TabOverview()
        assertTrue(gate.begin(0))
        gate.finish(20, false)
        assertFalse(gate.begin(3_019))
        assertTrue(gate.begin(3_020))
        gate.refreshed(3_040)
        gate.finish(3_050, false)
        assertFalse(gate.begin(18_039))
        assertTrue(gate.begin(18_040))
    }

    @Test fun newAccountCannotReuseAnotherAccountsWindow() {
        val old = TabOverview()
        old.refreshed(50)
        assertFalse(old.begin(100))
        assertTrue(TabOverview().begin(100))
    }
}
