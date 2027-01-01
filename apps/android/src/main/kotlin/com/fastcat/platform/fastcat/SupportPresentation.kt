package com.fastcat.platform.fastcat

internal enum class SupportState { New, Waiting, AI, Human, Closed }

internal fun supportState(state: String, assigned: Boolean, closed: Boolean, latest: Long) =
    when {
        closed || state == "closed" -> SupportState.Closed
        assigned || state == "human" -> SupportState.Human
        state == "ai" -> SupportState.AI
        state == "new" || (state.isEmpty() && latest == 0L) -> SupportState.New
        else -> SupportState.Waiting
    }

// Only the current device may open a pending request automatically. A user
// who selected "later" can still reopen it explicitly from the activity list.
internal fun canShowAssistance(
    state: String, current: Boolean, sequence: Long, through: Long,
    foreground: Boolean, automatic: Boolean,
) = foreground && current && sequence in 1L..through &&
    (state == "pending" || !automatic && state == "later")

// Group within one calendar day only (the renderer inserts the date separator).
internal data class ChatSender(val source: MessageSource, val round: Long, val name: String, val actor: String) {
    fun continues(previous: ChatSender) = source != MessageSource.System && this == previous
}

internal enum class MessageSource { User, Human, AI, System }

internal fun messageSource(source: String, staff: Boolean) =
    when (source) {
        "user" -> MessageSource.User
        "human" -> MessageSource.Human
        "ai" -> MessageSource.AI
        "system" -> MessageSource.System
        else -> if (staff) MessageSource.Human else MessageSource.User
    }

// A handoff is a separate send. It must never consume the composer's image, text or retry key.
internal class HumanHandoff(private val newKey: () -> String) {
    enum class Status { Ready, Sending, Failed, Sent }

    data class Request(val round: Long, val key: String)

    var status = Status.Ready
        private set

    private var round: Long? = null
    private var request: Request? = null

    fun sync(nextRound: Long, state: SupportState) {
        val available = state == SupportState.New || state == SupportState.AI
        if (round == nextRound && available) return
        round = nextRound.takeIf { available && it > 0 }
        request = null
        status = Status.Ready
    }

    fun begin(): Request? {
        val current = round ?: return null
        if (status == Status.Sending || status == Status.Sent) return null
        status = Status.Sending
        return request ?: Request(current, newKey()).also { request = it }
    }

    fun finish(sent: Request, success: Boolean) {
        if (request != sent || status != Status.Sending) return
        status = if (success) Status.Sent else Status.Failed
    }
}
