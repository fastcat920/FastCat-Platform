package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class ScrollUpdatesTest {
    @Test fun shortPageAcceptsDragsStartingOnInteractiveChildren() {
        // Invitation on a tall phone. The child ends at 2742 px, inside
        // the full height, but 345 px must still scroll above the tab bar.
        val viewport = 2787 - 387 - 390
        assertTrue(rootCanScroll(2355, viewport, 0, 1))
        assertFalse(rootCanScroll(2355, viewport, 0, -1))
        assertTrue(rootCanScroll(2355, viewport, 344, 1))
        assertFalse(rootCanScroll(2355, viewport, 345, 1))
        assertTrue(rootCanScroll(2355, viewport, 345, -1))
    }

    @Test fun unmeasuredOrFittingContentDoesNotStealTaps() {
        assertFalse(rootCanScroll(500, 0, 0, 1))
        assertFalse(rootCanScroll(500, 500, 0, 1))
        assertFalse(rootCanScroll(400, 500, 0, 1))
        assertFalse(rootCanScroll(501, 500, 0, 0))
        assertTrue(rootCanScroll(501, 500, 0, 1))
        assertTrue(rootCanScroll(4000, 500, 500, -1))
        assertTrue(rootCanScroll(4000, 500, 500, 1))
    }

    @Test fun edgeStretchAppliesToEveryScrollablePage() {
        assertTrue(rootHasScrollRange(2355, 2010))
        assertTrue(rootHasScrollRange(801, 800))
        assertTrue(rootHasScrollRange(1000, 800))
        assertTrue(rootHasScrollRange(1001, 800))
        assertFalse(rootHasScrollRange(800, 800))
        assertFalse(rootHasScrollRange(720, 800))
        assertFalse(rootHasScrollRange(100, 0))
    }

    @Test fun idleIsImmediateAndFlingExtendsTheWait() {
        val updates = ScrollUpdates()
        val shown = mutableListOf<Int>()
        updates.submit { shown.add(0) }
        assertEquals(0L, updates.drain(0))
        assertEquals(listOf(0), shown)
        updates.down()
        repeat(10) { i ->
            updates.submit { shown.add(i) }
            assertEquals(0L, updates.drain(1000L + i))
        }
        assertEquals(listOf(0), shown)
        updates.released(1200)
        assertTrue(updates.drain(1200) > 0)
        for (time in 1216L..3000L step 16L) {
            updates.moved(time)
            assertTrue(updates.drain(time) > 0)
        }
        assertEquals(listOf(0), shown)
        assertEquals(0L, updates.drain(3200))
        updates.drain(3300)
        assertEquals(listOf(0, 9), shown)
    }

    @Test fun anotherGestureInterruptsAndCancelReleases() {
        val updates = ScrollUpdates()
        var shown = false
        updates.moved(50)
        updates.submit { shown = true }
        assertTrue(updates.drain(60) > 0)
        updates.down()
        updates.drain(5000)
        assertFalse(shown)
        updates.released(5001)
        updates.drain(5200)
        assertTrue(shown)
    }

    @Test fun detachDropsWorkAndNextVisitDoesNotWait() {
        val updates = ScrollUpdates()
        updates.down()
        updates.submit { fail("stale account or page") }
        updates.moved(80)
        updates.reset()
        updates.drain(81)
        var shown = false
        updates.submit { shown = true }
        updates.drain(82)
        assertTrue(shown)
    }
}
