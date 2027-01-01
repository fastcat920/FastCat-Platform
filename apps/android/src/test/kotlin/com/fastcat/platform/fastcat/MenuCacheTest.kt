package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class MenuCacheTest {
    private val cache = MenuCache<String>()

    @Test fun shortLivedAndSessionScoped() {
        cache.remember("traffic", "previous", 1)
        cache.remember("content", "guides", 2)
        assertEquals("previous", cache.get("traffic", 30_000))
        assertNull(cache.get("traffic", 30_001))
        assertEquals("guides", cache.get("content", 30_001))
        cache.clear()
        assertNull(cache.get("content", 30_001))
    }

    @Test fun neverReuseActionsOrSensitiveRecords() {
        for (op in listOf("orders", "history", "quote", "devices", "noticePreferences", "tools", "unknown")) {
            cache.remember(op, "old", 0)
            assertNull(cache.get(op, 1))
        }
    }
}
