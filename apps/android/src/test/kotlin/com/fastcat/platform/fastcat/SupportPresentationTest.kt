package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SupportPresentationTest {
    @Test fun promptNeedsLiveIntroAndApprovalOnThisDevice() {
        fun can(state: String = "pending", current: Boolean = true, seq: Long = 9, after: Long = 9,
                active: Boolean = true, auto: Boolean = true) =
            canShowAssistance(state, current, seq, after, active, auto)
        assertEquals(true, can())
        assertEquals(false, can(seq = 0))
        assertEquals(false, can(current = false))
        assertEquals(false, can(after = 8))
        assertEquals(false, can(active = false))
        assertEquals(false, can("later"))
        assertEquals(true, can("later", auto = false))
        for (state in listOf("revoked", "used", "granted", "declined", "cancelled", "expired")) {
            assertEquals(false, can(state, auto = false))
        }
    }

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

    @Test fun chatGroupsFollowSenderAndRound() {
        val agent = ChatSender(MessageSource.Human, 1, "A", "")
        assertEquals(true, agent.continues(agent))
        assertEquals(false, agent.copy(round = 2).continues(agent))
        assertEquals(false, agent.copy(source = MessageSource.AI).continues(agent))
        assertEquals(false, agent.copy(name = "B").continues(agent))
        val system = agent.copy(source = MessageSource.System)
        assertEquals(false, system.continues(system))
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
