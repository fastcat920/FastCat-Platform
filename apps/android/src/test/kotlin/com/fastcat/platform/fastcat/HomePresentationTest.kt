package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Test

class HomePresentationTest {
    @Test fun articleWaitsForVisibleDetailAndSendsOnceAcrossFocusChanges() {
        val opening = ArticleOpening(expires = 0)
        assertEquals(false, opening.claim(visible = false, now = 10))
        assertEquals(true, opening.claim(visible = true, now = 11))
        assertEquals(false, opening.claim(visible = true, now = 12))
        assertEquals(false, opening.claim(visible = false, now = 13))
        assertEquals(false, opening.claim(visible = true, now = 14))
    }

    @Test fun expiredArticleCannotBeAcknowledgedAfterResume() {
        val opening = ArticleOpening(expires = 11)
        assertEquals(false, opening.claim(visible = false, now = 10))
        assertEquals(false, opening.claim(visible = true, now = 11))
        assertEquals(false, opening.claim(visible = true, now = 12))
        assertEquals(true, ArticleOpening(expires = 12).claim(visible = true, now = 11))
    }

    @Test fun storeUsesAvailableColumnsAndLimitsWideCards() {
        fun cards(width: Int, count: Int = 5) =
            planGrid(width, count, FCLayout.planMin, FCLayout.planMax, FCLayout.gap)
        assertEquals(CardGrid(1, 268, 0), cards(268))
        assertEquals(CardGrid(1, 420, 99), cards(619))
        assertEquals(CardGrid(2, 304, 0), cards(620))
        assertEquals(CardGrid(3, 304, 0), cards(936))
        assertEquals(CardGrid(1, 420, 540), cards(1500, 1))
        assertEquals(CardGrid(2, 420, 324), cards(1500, 2))
    }

    @Test fun fadeIsClearAtContentBoundaryAndProtectsTitle() {
        assertEquals(0, edgeOpacity(0f, 1f))
        assertEquals(0, edgeOpacity(0f, 0.9f))
        assertEquals(128, edgeOpacity(0.5f, 1f))
        assertEquals(255, edgeOpacity(1f, 1f))
        assertEquals(230, edgeOpacity(1f, 0.9f))
    }

    @Test fun textRespectsSystemScaleUpToTheClientLimit() {
        assertEquals(0.85f, clientFontScale(0.85f))
        assertEquals(1.17f, clientFontScale(1.17f))
        assertEquals(1.25f, clientFontScale(2f))
    }

    @Test fun bulletinMotionUsesPageStrideInEitherDirection() {
        assertEquals(0f, pageProgress(92f, 0))
        assertEquals(0f, pageProgress(0f, 416))
        assertEquals(0.5f, pageProgress(-208f, 416))
        assertEquals(0.5f, pageProgress(208f, 416))
        assertEquals(1f, pageProgress(416f, 416))
        assertEquals(1f, pageProgress(-430f, 416))
    }

    @Test fun switchingInputMethodsKeepsOneSlot() {
        for (available in listOf(1499, 1630, 2200, 2274, 2274, 1880, 1499)) {
            assertEquals(1499, available - paletteSpace(2274, available, 775, 510))
        }
        assertEquals(208, paletteSpace(400, 400, 270, 192))
        assertEquals(0, paletteSpace(400, 140, 270, 192))
    }

    @Test fun onlyHomeAggregatesInboxAndChat() {
        assertEquals(listOf(15, 0, 0, 0), (0..3).map { tabUnread(it, 12, 3) })
        assertEquals(listOf(1, 0), listOf(0, 3).map { tabUnread(it, 1, 0) })
        assertEquals(3, tabUnread(0, 0, 3))
        assertEquals(0, tabUnread(0, 0, 0))
    }

    @Test fun trafficPreservesSmallDailyTransfers() {
        assertEquals("0 B", traffic(0))
        assertEquals("123 B", traffic(123))
        assertEquals("1.5 KB", traffic(1536))
        assertEquals("1.0 MB", traffic(1L shl 20))
        assertEquals("2.00 GB", traffic(2L shl 30))
    }

    @Test fun homeUsageNeverOverstatesProgress() {
        assertEquals(0, quotaDisplay(0, 15).usedPermille)
        assertEquals(0, quotaDisplay(50, -1).usedPermille)
        assertEquals(344, quotaDisplay(500, 172).usedPermille)
        assertEquals(899, quotaDisplay(10000, 8999).usedPermille)
        assertEquals(1000, quotaDisplay(10, 18).usedPermille)
    }

    @Test fun missingAccountIsOnlyAnErrorAfterARealFailure() {
        assertEquals(OverviewState.Loading, resolveOverviewState(false, false))
        assertEquals(OverviewState.Failed, resolveOverviewState(false, true))
        assertEquals(OverviewState.Ready, resolveOverviewState(true, false))
        assertEquals(OverviewState.Ready, resolveOverviewState(true, true))
    }

    @Test fun previewsArePrivateToTheCurrentSessionAndAgeIndependently() {
        val at = 123456L
        fun valid(scope: String, stored: String, age: Long, news: Boolean = false) =
            previewCurrent(scope, stored, at, at + age, news)
        assertEquals(false, valid("", "", 0))
        assertEquals(false, valid("old", "new", 0))
        assertEquals(false, valid("a", "a", -1))
        assertEquals(true, valid("a", "a", 899, news = true))
        assertEquals(false, valid("a", "a", 900, news = true))
        assertEquals(true, valid("a", "a", 86399))
        assertEquals(false, valid("a", "a", 86400))
    }

    @Test fun upperSlotAccountsForThePlanBeforeAnyDataArrives() {
        assertEquals(160, homeInfoReserve(640, 1f))
        assertEquals(197, homeInfoReserve(640, 1.25f))
        assertEquals(172, homeInfoReserve(844, 1f))
        assertEquals(209, homeInfoReserve(844, 1.25f))
    }

    @Test fun smallHomeStillAllowsLargeType() {
        assertEquals(102, homeDiameter(649, 1.15f))
        assertEquals(114, homeDiameter(650, 1f))
        assertEquals(114, homeDiameter(739, 1f))
        assertEquals(128, homeDiameter(740, 1f))
        assertEquals(102, homeDiameter(640, 1f))
        assertEquals(128, homeDiameter(840, 1f))
        assertEquals(114, homeDiameter(640, 1.3f))
        assertEquals(114, homeDiameter(840, 1.3f))
    }

    @Test fun accountAndHomeMeterShowUsedWhileBalanceShowsRemaining() {
        assertEquals(QuotaDisplay(328, 344), quotaDisplay(500, 172))
        assertEquals(QuotaDisplay(500, 0), quotaDisplay(500, 0))
    }

    @Test fun quotaBoundaries() {
        assertEquals(QuotaDisplay(0, 0), quotaDisplay(0, 1))
        assertEquals(QuotaDisplay(0, 1000), quotaDisplay(10, 10))
        assertEquals(QuotaDisplay(0, 1000), quotaDisplay(10, 20))
        assertEquals(QuotaDisplay(10, 0), quotaDisplay(10, -1))
    }

    @Test fun pendingChangesOverrideLastConnection() {
        assertEquals(ConnectionDisplay.Switching, connectionDisplay(true, true, true))
        assertEquals(ConnectionDisplay.Recovering, connectionDisplay(true, false, true))
        assertEquals(ConnectionDisplay.Connected, connectionDisplay(true, false, false))
        assertEquals(ConnectionDisplay.Offline, connectionDisplay(false, false, false))
    }
}
