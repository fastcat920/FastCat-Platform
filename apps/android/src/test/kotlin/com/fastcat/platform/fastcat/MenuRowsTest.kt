package com.fastcat.platform.fastcat

import org.junit.Assert.*
import org.junit.Test

class MenuRowsTest {
    @Test fun splitWithoutDroppingOrReorderingRows() {
        val original = (1..31).toList()
        val output = mutableListOf<Int>()
        val pending = original.iterator()
        val batches = mutableListOf<Int>()
        do {
            val count = output.size
            val more = pending.appendMenuBatch({ 0L }) { output.add(it) }
            batches.add(output.size - count)
        } while (more)
        assertEquals(original, output)
        assertEquals(listOf(6, 6, 6, 6, 6, 1), batches)
    }

    @Test fun aSlowOrderYieldsImmediatelyAndEmptyListStops() {
        var time = 0L
        val pending = listOf(1, 2).iterator()
        val output = mutableListOf<Int>()
        fun frame() = pending.appendMenuBatch({ time }) { time += 3_000_000L; output.add(it) }
        assertTrue(frame())
        assertEquals(listOf(1), output)
        assertFalse(frame())
        assertFalse(frame())
        assertEquals(listOf(1, 2), output)
    }
}
