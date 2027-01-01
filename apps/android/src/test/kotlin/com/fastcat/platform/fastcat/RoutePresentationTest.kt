package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Test

class RoutePresentationTest {
    private val rules = listOf(
        RouteCountry("🇭🇰", listOf("香港", "HONG KONG"), listOf("HK", "HKG")),
        RouteCountry("🇸🇬", listOf("新加坡", "SINGAPORE"), listOf("SG", "SGP")),
    )

    @Test fun explicitFlagsComeBeforeNameAndWholeCodeMatches() {
        assertEquals("🇸🇬", routeFlag("香港 · 🇸🇬", rules))
        assertEquals("🇭🇰", routeFlag("hk-01", rules))
        assertEquals("🇭🇰", routeFlag("Hong Kong 1", rules))
        assertEquals("🇸🇬", routeFlag("新加坡 02", rules))
        assertEquals("🇹🇼", routeFlag("twn12", rules))
        assertEquals("🌐", routeFlag("NETWORK", rules))
        assertEquals("🌐", routeFlag("SGateway", rules))
    }

    @Test fun automaticLatencyUsesTheActiveLineOrEligibleCandidates() {
        val lines = listOf("one", "two", "three")
        val excluded = setOf("two")
        assertEquals(listOf("two"), autoTargets(lines, excluded, "two"))
        assertEquals(listOf("one", "three"), autoTargets(lines, excluded, ""))
        assertEquals(listOf("one", "three"), autoTargets(lines, excluded, "deleted"))
        assertEquals(emptyList<String>(), autoTargets(lines, lines.toSet(), ""))
    }

    @Test fun aNarrowScreenMakesRoomForAllControlsBeforeItScrolls() {
        assertEquals(228, homeTopSpace(694, 306, 156, 350))
        assertEquals(112, homeTopSpace(430, 243, 134, 318))
        assertEquals(0, homeTopSpace(220, 130, 134, 300))
    }
}
