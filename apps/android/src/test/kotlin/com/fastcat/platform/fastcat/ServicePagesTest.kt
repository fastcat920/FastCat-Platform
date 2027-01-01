package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class ServicePagesTest {
    @Test fun columnLayoutFitsContentIncludingGapsAndAmount() {
        assertEquals(282, serviceColumnsWidth(intArrayOf(63, 86, 66), 12))
        assertEquals(261, serviceColumnsWidth(intArrayOf(464, 127), 12, firstMinimum = 122))
        assertEquals(312, serviceColumnsWidth(intArrayOf(229, 178), 12, firstMinimum = 122))
    }

    @Test fun quotaUsesWholeGBAndKeepsLegacyOrdersDistinct() {
        assertEquals("—", orderQuota(0))
        assertEquals("50 GB", orderQuota(50L shl 30))
        assertEquals("512 MB", orderQuota(512L shl 20))
    }

    @Test fun dailyTrafficUsesBytesAndScalesLikeTheNativeReader() {
        assertEquals("0 B", serviceTraffic(0))
        assertEquals("1.00 KB", serviceTraffic(1024))
        assertEquals("12.0 MB", serviceTraffic(12L shl 20))
        assertEquals("101 GB", serviceTraffic(101L shl 30))
        assertEquals("1024 GB", serviceTraffic(1L shl 40))
    }

    @Test fun diagnosticsOnlyAcceptAHostAndKeepSkippedOutOfFailures() {
        assertTrue(diagnosticDomain("www.example.org"))
        assertTrue(diagnosticDomain("web-2.example.org"))
        for (input in listOf("", "example", "10.0.0.1", "a.-example", "a..b", "abc.com:8080", "https://example.org", "a".repeat(64) + ".com")) {
            assertFalse(input, diagnosticDomain(input))
        }
        assertEquals(ProbeTone.SKIP, ProbeTone.forStatus("skipped"))
        assertEquals(ProbeTone.WARN, ProbeTone.forStatus("restricted"))
        assertEquals(ProbeTone.FAIL, ProbeTone.forStatus("failed"))
        assertEquals(ProbeTone.OK, ProbeTone.forStatus("ok"))
    }
}
