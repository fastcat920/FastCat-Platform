package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SupportPresentationTest {
    @Test fun receptionAndLegacyStates() {
        assertEquals(SupportState.New, supportState("", false, false, 0))
        assertEquals(SupportState.Waiting, supportState("", false, false, 3))
        assertEquals(SupportState.AI, supportState("ai", false, false, 3))
        assertEquals(SupportState.Human, supportState("ai", true, false, 3))
        assertEquals(SupportState.Closed, supportState("human", true, true, 3))
    }

    @Test fun sourcesUseOldStaffFlagOnlyForUnknownSources() {
        assertEquals(MessageSource.AI, messageSource("ai", true))
        assertEquals(MessageSource.System, messageSource("system", true))
        assertEquals(MessageSource.User, messageSource("user", false))
        assertEquals(MessageSource.Human, messageSource("human", false))
        assertEquals(MessageSource.User, messageSource("", false))
        assertEquals(MessageSource.Human, messageSource("", true))
    }

    @Test fun handoffRetryIsIsolatedAndIdempotent() {
        var keys = 0
        val handoff = HumanHandoff { "test-" + ++keys }
        assertNull(handoff.begin())
        handoff.sync(2, SupportState.AI)
        val request = requireNotNull(handoff.begin())
        assertEquals(2L, request.round)
        assertNull(handoff.begin())
        handoff.finish(request, false)
        assertEquals(HumanHandoff.Status.Failed, handoff.status)
        handoff.sync(2, SupportState.AI)
        assertEquals(request, handoff.begin())
        handoff.finish(request, true)
        assertNull(handoff.begin())
        assertEquals(1, keys)
        handoff.sync(2, SupportState.Human)
        assertNull(handoff.begin())
        handoff.sync(2, SupportState.AI)
        assertNotEquals(request, handoff.begin())
    }

    @Test fun aLateResultCannotChangeTheNextConversation() {
        var keys = 0
        val handoff = HumanHandoff { "test-" + ++keys }
        handoff.sync(0, SupportState.AI)
        assertNull(handoff.begin())
        handoff.sync(1, SupportState.New)
        val old = requireNotNull(handoff.begin())
        handoff.sync(2, SupportState.AI)
        val fresh = requireNotNull(handoff.begin())
        handoff.finish(old, true)
        assertEquals(HumanHandoff.Status.Sending, handoff.status)
        assertNotEquals(old.key, fresh.key)
        handoff.sync(2, SupportState.Closed)
        assertNull(handoff.begin())
    }
}
