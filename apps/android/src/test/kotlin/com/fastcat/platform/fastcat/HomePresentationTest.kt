package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Test

class HomePresentationTest {
    @Test fun tabsKeepTheirIdsWhenStoreOrInviteIsHidden() {
        val tabs = TabCounts(2, 4, 5)
        assertEquals(listOf(1, 2, 4, 8), (0..3).map { tabs.forTab(it, 12, 3) })
        assertEquals(5, tabs.forTab(3, 12, 0))
        assertEquals(0, TabCounts().forTab(3, 0, 0))
    }

    @Test fun leftMatchesMeter() {
        assertEquals(QuotaDisplay(328, 656), quotaDisplay(500, 172))
        assertEquals(QuotaDisplay(500, 1000), quotaDisplay(500, 0))
    }

    @Test fun quotaBoundaries() {
        assertEquals(QuotaDisplay(0, 0), quotaDisplay(0, 1))
        assertEquals(QuotaDisplay(0, 0), quotaDisplay(10, 10))
        assertEquals(QuotaDisplay(0, 0), quotaDisplay(10, 20))
        assertEquals(QuotaDisplay(10, 1000), quotaDisplay(10, -1))
    }

    @Test fun pendingChangesOverrideLastConnection() {
        assertEquals(ConnectionDisplay.Switching, connectionDisplay(true, true, true))
        assertEquals(ConnectionDisplay.Recovering, connectionDisplay(true, false, true))
        assertEquals(ConnectionDisplay.Connected, connectionDisplay(true, false, false))
        assertEquals(ConnectionDisplay.Offline, connectionDisplay(false, false, false))
    }
}
