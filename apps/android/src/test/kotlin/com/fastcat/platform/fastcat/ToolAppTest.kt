package com.fastcat.platform.fastcat

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ToolAppTest {
    @Test fun exclusionsStayEditable() {
        val app = ToolApp("com.example.tool", "测试", true)
        assertTrue(app.matches("EXAMPLE", true, true, false))
        assertFalse(app.matches("", false, false, false))
        assertFalse(app.matches("测试", false, true, true))
        assertTrue(app.matches("测试", false, false, true))
        assertTrue(ToolApp("lost", "lost", false, false).matches("lost", true, true, false))
    }
}
