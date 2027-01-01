package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ServiceCardsTest {
    private val services = listOf("A", "B", "C")

    @Test fun fullModeDoesNotEraseCustomTargets() {
        val selection = MediaSelection(services, listOf("C", "A", "C", "removed"))
        assertTrue(selection.custom)
        assertEquals(listOf("A", "C"), selection.targets())
        selection.custom = false
        assertEquals(services, selection.targets())
        selection.custom = true
        assertEquals(listOf("A", "C"), selection.targets())
        selection.chosen.clear()
        assertTrue(selection.targets().isEmpty())
    }

    @Test fun aSavedFullRunAndMissingServicesUseFullMode() {
        for (saved in listOf(services, emptyList(), listOf("removed"))) {
            val selection = MediaSelection(services, saved)
            assertFalse(selection.custom)
            assertEquals(services, selection.targets())
        }
        assertTrue(MediaSelection(emptyList(), services).targets().isEmpty())
    }

    @Test fun checkResultsFollowReportCategories() {
        assertEquals(CheckStatus.OK, checkStatus("ok"))
        for (status in listOf("warning", "verification", "restricted", "uncertain", "originalsOnly")) {
            assertEquals(CheckStatus.WARNING, checkStatus(status))
        }
        assertEquals(CheckStatus.SKIPPED, checkStatus("skipped"))
        assertEquals(CheckStatus.TIMEOUT, checkStatus("timeout"))
        assertEquals(CheckStatus.CERTIFICATE, checkStatus("certificate"))
        assertEquals(CheckStatus.FAILED, checkStatus("offline"))
    }
}
