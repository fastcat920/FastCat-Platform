package com.fastcat.platform.fastcat

import java.util.Locale
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LanguageTest {
    @Test fun followsChineseIncludingTraditionalAndRespectsOverrides() {
        for (tag in listOf("zh", "zh-Hans-CN", "zh-Hant-TW", "zh-HK")) {
            val locale = Locale.forLanguageTag(tag)
            assertFalse(InterfaceLanguage.usesEnglish("system", locale))
            assertTrue(InterfaceLanguage.usesEnglish("en", locale))
        }
        for (locale in listOf(Locale.JAPAN, Locale.ENGLISH, Locale.GERMANY)) {
            assertTrue(InterfaceLanguage.usesEnglish("system", locale))
            assertFalse(InterfaceLanguage.usesEnglish("zh", locale))
        }
    }

    @Test fun newMessagesOnlyAndNeverReplayChatAfterLeaving() {
        val s = NoticeSounds()
        assertFalse(s.advance(7, 6, 7, false))
        assertFalse(s.advance(8, 6, 8, true))
        assertFalse(s.advance(8, 6, 8, false))
        assertTrue(s.advance(9, 9, 8, true))
        assertFalse(s.advance(11, 0, 0, false))
        assertFalse(s.advance(10, 10, 0, false))
        assertTrue(s.advance(12, 0, 12, false))
        assertTrue(s.accept("notification/10"))
        assertFalse(s.accept("notification/10"))
        assertTrue(s.accept("chat/10"))
    }
}
