package app.dnbg.crook

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.RemoteInput
import android.content.Context
import android.content.Intent
import android.graphics.drawable.Icon
import android.media.AudioAttributes
import android.media.RingtoneManager
import android.net.Uri
import android.os.Bundle
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException

/** The channel of cards that alert with Android's default sound, whose vibration and the rest each channel of another sound starts with. */
const val CHANNEL = "cards"
private const val SILENT_CHANNEL = "cards-silent"

/** Starts the id of the channel of cards that alert with a sound of the operator's choice: Android fixes a channel's sound once it exists. */
private const val SOUND_CHANNEL = "cards-sound-"
private const val MAX_BUTTONS = 3

/** Android keeps no more of a notification's text, in characters. */
const val MAX_TEXT = 1024

// Each notification carries itself, so that it can be drawn again with a
// change, and each of its buttons carries it for the press.
private const val EXTRA_SHOWN = "app.dnbg.crook.shown"
const val EXTRA_BUTTON = "app.dnbg.crook.button"
const val EXTRA_HOST = "app.dnbg.crook.host"
const val EXTRA_CARD = "app.dnbg.crook.card"

/** Marks an intent that opens the app on its Inbox tab. */
const val EXTRA_INBOX = "app.dnbg.crook.inbox"
const val INPUT_TEXT = "app.dnbg.crook.text"

/** The notification that some cards may have been missed. */
private const val MISSED_TAG = "missed"

/** The id of a notification's own Snooze, which no server knows of. */
const val SNOOZE = "snooze"

/**
 * A button of a notification: [action] of the card, or of its ask [ask], with
 * the [option] it answers, or with typed text when [typed].
 */
@Serializable
data class Button(val label: String, val action: Action, val ask: String? = null, val option: String? = null, val typed: Boolean = false)

/**
 * The buttons a card's notification has room for: those that answer, then
 * Dismiss, then Snooze. A card with several asks has none that answer, but
 * keeps Merge when exactly one of them offers it, to press by itself. A question whose options, but for one that
 * types an answer, do not all fit gets none, since a part of the answers misleads. One that
 * types an answer gets a button only in a place left over. A question that
 * takes several answers has no button for an option, which would be all of the
 * answer.
 */
fun notificationButtons(card: Item, snooze: Long): List<Button> {
    val answers = mutableListOf<Button>()
    val merges = card.asks.flatMap { ask -> ask.actions.filter { isMerge(it) && !it.tick }.map { Button(it.label, it, ask.key) } }
    if (card.asks.size == 1) {
        val ask = card.asks.single()
        val send = sendOf(card)
        val (typed, plain) = ask.actions.filter { it.id.startsWith("option-") }.partition { it.input == "text" }
        val options = plain.map { Button(it.label, it, ask.key) } +
            (send?.takeIf { !ask.multiSelect }?.let { a -> ask.options.map { Button(it.label, a, ask.key, option = it.label) } } ?: emptyList())
        // Nobody can allow what they can't read whole, and a longer text is cut.
        val whole = ask.kind != "blocked" || ask.text.trim().length <= MAX_TEXT
        if (whole && options.size <= MAX_BUTTONS) {
            answers += merges + options
            if (answers.size < MAX_BUTTONS) answers += typed.map { Button(it.label, it, ask.key, typed = true) }
        }
        if (send != null && answers.none { it.typed }) answers += Button("Reply", send, ask.key, typed = true)
    } else if (merges.size == 1) {
        answers += merges
    }
    val dismiss = card.actions.filter { it.id == "dismiss" }.map { Button(it.label, it) }
    val later = Button("Snooze ${lengthText(snooze)}", Action(SNOOZE, "Snooze", "effect"))
    return (answers + dismiss + later).take(MAX_BUTTONS)
}

/**
 * The text of [card]'s notification: its asks, numbered when there are several,
 * each over its options when they are not its buttons, cut at Android's limit.
 */
fun notificationText(card: Item): String {
    val buttons = notificationButtons(card, HOUR).mapNotNull { it.option }
    val asks = card.asks.map { ask ->
        val options = ask.options.map { it.label }.takeUnless(buttons::containsAll).orEmpty()
        (listOf(ask.text.trim()) + options.map { "- $it" }).joinToString("\n")
    }
    val text = if (asks.size == 1) asks.single() else asks.mapIndexed { i, t -> "${i + 1}. $t" }.joinToString("\n\n")
    return if (text.length <= MAX_TEXT) text else text.take(MAX_TEXT - 1) + "…"
}

/** A card's notification as it shows. */
@Serializable
data class Shown(
    val host: String,
    val card: Item,
    /** The time of the event or list the card came from, in Unix milliseconds. */
    val time: Long,
    /** When it was first posted. */
    val posted: Long,
    /** When its buttons last changed. */
    val changed: Long = posted,
    val press: State = State.NONE,
    /** What came of the last press, or that it runs. */
    val result: String? = null,
    /** How long its Snooze lasts, in milliseconds, as its button says. */
    val snooze: Long = HOUR,
    /** Whether it was posted silently because someone was at a machine, and its sound is still owed. */
    val quiet: Boolean = false,
) {
    enum class State {
        NONE,
        RUNNING,

        /** The press went through. */
        DONE,

        /** The press may not have gone through, or did nothing. */
        ENDED,
    }

    /** None while a press runs, nor once it ended, until an event shows that the card is still there. */
    val buttons: List<Button> get() = if (press == State.NONE) notificationButtons(card, snooze) else emptyList()
}

/**
 * The cards' notifications, one at most for each agent. An event is applied
 * only if it is newer than the notification of its agent, so events can come
 * late, twice and in any order. Each notification keeps its card and the time
 * of the event it came from, and nothing else is stored: reading the list puts
 * right what an event got wrong.
 *
 * While the machines say someone is at one, a card that would sound posts
 * silently instead. When that ends, the newest of them sounds once.
 *
 * A card of a turn's asks alerts unless the operator knows its request waits
 * on them, as [knows] says, and posts silently otherwise, so that the shade
 * shows the current card. [alerted] hears of each request that has alerted,
 * once its sound is no longer owed.
 */
class Notifications(
    private val context: Context,
    /** How the cards of each machine notify. */
    private val settings: () -> Settings = { Settings() },
    private val now: () -> Long = System::currentTimeMillis,
    /** When the quiet that the machines' presence makes ends, or null when it makes none. */
    private val quietUntil: () -> Long? = { null },
    /** Has [settleQuiet] run again at the given time, in Unix milliseconds. */
    private val wakeAt: (Long) -> Unit = {},
    /** Whether the operator knows that the card of the host waits on them. */
    private val knows: (host: String, card: Item) -> Boolean = { _, _ -> false },
    /** The card of the host has alerted, or the operator has otherwise seen it. */
    private val alerted: (host: String, card: Item) -> Unit = { _, _ -> },
) {
    private val manager = context.getSystemService(NotificationManager::class.java).also {
        it.createNotificationChannel(NotificationChannel(CHANNEL, "Cards", NotificationManager.IMPORTANCE_HIGH))
        it.createNotificationChannel(NotificationChannel(SILENT_CHANNEL, "Cards, silent", NotificationManager.IMPORTANCE_LOW))
    }

    /** Whether Android shows them, on every channel the settings post cards to. */
    val allowed: Boolean
        get() = manager.areNotificationsEnabled() && used().none { manager.getNotificationChannel(it)?.importance == NotificationManager.IMPORTANCE_NONE }

    /** The channels the settings post cards to. One not made yet is made as it is first needed. */
    private fun used(): Set<String> {
        val now = settings()
        val alerts = now.alerts.values + now.machines.values.flatMap { it.alerts.values }
        val sounds = listOf(now.sound) + now.machines.values.map { it.sound }
        return sounds.map(::soundChannel).toSet() + (if (Alert.SILENT in alerts) setOf(SILENT_CHANNEL) else emptySet())
    }

    /**
     * Applies [event] of [host] to its notifications. [snoozed] is the snooze
     * running for the event's agent, if any. A card that is new to the
     * notification alerts.
     */
    @Synchronized
    fun apply(host: String, event: Event, snoozed: Snooze?) {
        event.card?.let { rename(host, it) }
        val showing = showing(host)
        when (event.kind) {
            Event.CARD -> {
                val card = event.card!!
                val shown = showing[card.agent.key]
                if (shown != null && !event.movesOnFrom(shown.card, shown.time)) return
                if (snoozed != null && snoozed.covers(card)) return
                notify(host, card, event.observedAtMs)
            }
            Event.GONE, Event.CURRENT -> showing.values.filter { event.movesOnFrom(it.card, it.time) }.forEach(::cancel)
        }
    }

    /**
     * Takes away [host]'s notifications that [list], which the open app shows,
     * stands for: those of its cards, and those older than it, whose agents
     * have another card there or none. It says nothing of an agent it leaves out
     * while the machine's core could not read all of them. One whose press runs
     * stays while its card may be there, since what comes of the press shows on
     * it.
     */
    @Synchronized
    fun listed(host: String, list: ItemList) {
        list.items.forEach { rename(host, it) }
        val agents = list.items.map { it.agent.key }.toSet()
        for (shown in showing(host).values) {
            val card = shown.card
            if (shown.press == Shown.State.RUNNING && list.items.any { it.mayBe(card.id, card.agent.key, card.isBlocked) }) continue
            val older = shown.time < list.observedAtMs && (list.unreadable.isEmpty() || card.agent.key in agents)
            if (older || list.items.any { it.id == card.id }) cancel(shown)
        }
    }

    /**
     * Moves the notification that shows under the name crook 6 gave [card]'s
     * agent to the agent's own, without a sound. One of an earlier agent of
     * the terminal goes.
     */
    private fun rename(host: String, card: Item) {
        val to = Renaming.of(card) ?: return
        val shown = showing(host)[card.former!!.agent] ?: return
        cancel(shown)
        if (to.names(shown.card.id)) post(shown.copy(card = to.card(shown.card)), channel = SILENT_CHANNEL)
    }

    /** Posts [card] of [host], as of [time], with a sound: a snooze of it is up. */
    @Synchronized
    fun snoozeUp(host: String, card: Item, time: Long) = notify(host, card, time)

    /**
     * Posts [card] of [host], as of [time], as a new notification, unless its
     * alert is Off, which takes away its agent's earlier one. A card whose
     * request the operator knows of posts silently.
     */
    private fun notify(host: String, card: Item, time: Long) {
        val settings = settings()
        if (settings.alertOf(host, card) == Alert.OFF) {
            showing(host)[card.agent.key]?.let(::cancel)
            return
        }
        val shown = Shown(host, card, time, now(), snooze = settings.snooze)
        if (knows(host, card)) post(shown, alert = false, channel = SILENT_CHANNEL) else sound(shown)
    }

    /**
     * Posts [shown] with its alert. One whose alert is Sound posts silently
     * while someone is at a machine, owing its sound, and otherwise its sound
     * pays what the quiet cards owe.
     */
    private fun sound(shown: Shown) {
        val alert = settings().alertOf(shown.host, shown.card)
        val end = quietEnd().takeIf { alert == Alert.SOUND }
        // The card owes its sound until the quiet ends, which no event may say.
        if (end != null) wakeAt(end) else if (alert == Alert.SOUND) unmark()
        val quiet = end != null
        post(shown.copy(quiet = quiet), alert = true)
        if (!quiet) alerted(shown.host, shown.card)
    }

    /** When the quiet ends, or null when there is none. */
    private fun quietEnd(): Long? = if (settings().quietAtComputer) quietUntil() else null

    /**
     * Brings the notifications in line with the machines' presence: while it
     * quiets the phone, has this run again when that ends, and once it no
     * longer does, posts the newest quiet card whose alert is Sound again with
     * its sound, and the other quiet cards stay silent.
     */
    @Synchronized
    fun settleQuiet() {
        quietEnd()?.let { return wakeAt(it) }
        val quiet = all().filter { it.quiet }
        val loud = quiet.filter { settings().alertOf(it.host, it.card) == Alert.SOUND }.maxByOrNull { it.posted }
        quiet.forEach { post(it.copy(quiet = false), alert = it === loud) }
        quiet.forEach { alerted(it.host, it.card) }
    }

    /** Clears every quiet mark without a sound: the sound that clears them, or the app opened, stands for theirs. */
    private fun unmark() = all().filter { it.quiet }.forEach {
        post(it.copy(quiet = false))
        alerted(it.host, it.card)
    }

    /** Takes away the notification of [card] of [host], as a snooze does. */
    @Synchronized
    fun remove(host: String, card: String) {
        showing(host).values.filter { it.card.id == card }.forEach(::cancel)
    }

    /** Takes away everything of [host]. */
    @Synchronized
    fun forget(host: String) {
        showing(host).values.forEach(::cancel)
    }

    /**
     * Brings the notifications in line with the settings: takes away those of
     * [hosts] whose cards no longer notify, and the channels of
     * sounds no longer chosen once nothing shows on them, since Android takes
     * a channel's notifications away with it.
     */
    @Synchronized
    fun settled(hosts: Collection<String>) {
        hosts.flatMap { showing(it).values }.filter { settings().alertOf(it.host, it.card) == Alert.OFF }.forEach(::cancel)
        val used = used()
        val showing = manager.activeNotifications.map { it.notification.channelId }.toSet()
        manager.notificationChannels
            .filter { it.id.startsWith(SOUND_CHANNEL) && it.id !in used && it.id !in showing }
            .forEach { manager.deleteNotificationChannel(it.id) }
    }

    /** The channel of [card] of [host], made when it is the first with its sound. */
    private fun channelOf(host: String, card: Item): String {
        val now = settings()
        if (now.alertOf(host, card) == Alert.SILENT) return SILENT_CHANNEL
        val sound = now.soundOf(host)
        val id = soundChannel(sound)
        if (sound != null && manager.getNotificationChannel(id) == null) {
            val cards = manager.getNotificationChannel(CHANNEL)
            val channel = NotificationChannel(id, "Cards: ${soundTitle(context, sound)}", cards.importance)
            channel.setSound(Uri.parse(sound), AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION).build())
            channel.enableVibration(cards.shouldVibrate())
            channel.vibrationPattern = cards.vibrationPattern
            channel.enableLights(cards.shouldShowLights())
            channel.lightColor = cards.lightColor
            channel.setShowBadge(cards.canShowBadge())
            manager.createNotificationChannel(channel)
        }
        return id
    }

    private fun soundChannel(sound: String?) = if (sound == null) CHANNEL else SOUND_CHANNEL + sound.hashCode().toUInt().toString(16)

    /** Says that some cards may have been missed. Tapping it opens the app. */
    fun missed() {
        val built = Notification.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.notification)
            .setContentTitle("Some cards may have been missed")
            .setContentText("Open the inbox to see them all.")
            .setContentIntent(PendingIntent.getActivity(context, 0, Intent(context, MainActivity::class.java).putExtra(EXTRA_INBOX, true), PendingIntent.FLAG_IMMUTABLE))
            .setAutoCancel(true)
        manager.notify(MISSED_TAG, 0, built.build())
    }

    /**
     * Takes away the notification that cards may have been missed, since the
     * open app reads every list, and owes no sound for a quiet card, since the
     * operator sees it.
     */
    @Synchronized
    fun opened() {
        manager.cancel(MISSED_TAG, 0)
        unmark()
    }

    /**
     * Shows that a press of [button] on [shown] runs, and reports whether it
     * may: a second press of a notification does not, nor one on a button that
     * has only just appeared.
     */
    @Synchronized
    fun begin(shown: Shown, button: Button): Boolean {
        // Gone while the operator unlocked the phone: the server says whether the card is too.
        val current = showing(shown.host)[shown.card.agent.key]?.takeIf { it.card.id == shown.card.id } ?: return true
        if (current.press != Shown.State.NONE) return false
        // Typed text was meant for the button that took it.
        if (!button.typed && now() - current.changed < SETTLE_MILLIS) return false
        post(current.copy(press = Shown.State.RUNNING, result = pressText(button.label, null)))
        return true
    }

    /**
     * Shows what came of a press of the button [label] on [card], if its
     * notification still shows. A press that did not go through leaves its
     * request waiting on an operator who thinks it off their hands, so the
     * notification of a card of the request alerts, unless they know of it
     * again by now.
     */
    @Synchronized
    fun end(host: String, card: Item, label: String, outcome: Outcome) {
        val shown = answered(host, card, label, outcome) ?: return
        when {
            outcome !is Outcome.Done && shown.card.request != null && !knows(host, shown.card) -> sound(shown)
            shown.card.id == card.id -> post(shown)
        }
    }

    /**
     * Alerts for a press of the button [label] on [card], made in the app,
     * which did not go through and ended with the app no longer in front: on
     * the notification of a card of its request, or else on a new one of
     * [listed], as of [time], the card that the last list read has of the
     * request, if any. A card whose alert is Off posts none.
     */
    @Synchronized
    fun undone(host: String, card: Item, listed: Item?, time: Long, label: String, outcome: Outcome) {
        val settings = settings()
        val shown = answered(host, card, label, outcome)
            ?: listed?.let { Shown(host, it, time, now(), snooze = settings.snooze).ended(label, outcome) }
            ?: return
        if (settings.alertOf(host, shown.card) != Alert.OFF) sound(shown)
    }

    /**
     * What the notification of [card], or of another card of its request, is to
     * show once a press of the button [label] on [card] ended, or null when
     * none shows. Only [card]'s own says what came of the press.
     */
    private fun answered(host: String, card: Item, label: String, outcome: Outcome): Shown? {
        val showing = showing(host)[card.agent.key] ?: return null
        return when {
            showing.card.id == card.id -> showing.ended(label, outcome)
            card.request != null && showing.card.request == card.request -> showing
            else -> null
        }
    }

    /** Takes away the notification of the card [id] of [host] if it still says that its press went through. */
    @Synchronized
    fun doneSeen(host: String, id: String) {
        showing(host).values.filter { it.card.id == id && it.press == Shown.State.DONE }.forEach(::cancel)
    }

    /** It with what came of a press of the button [label]. */
    private fun Shown.ended(label: String, outcome: Outcome): Shown {
        val lost = if (outcome is Outcome.Lost) " Tap to see whether the card is still there." else ""
        val press = when (outcome) {
            is Outcome.Done -> Shown.State.DONE
            is Outcome.Failed -> Shown.State.NONE
            Outcome.Stale, is Outcome.Lost -> Shown.State.ENDED
        }
        return copy(press = press, result = pressText(label, outcome) + lost, changed = now())
    }

    /** The notifications of [host] that show, by agent. */
    fun showing(host: String): Map<String, Shown> = manager.activeNotifications
        .filter { it.tag?.startsWith(tag(host, "")) == true }
        .mapNotNull { shownIn(it.notification.extras) }
        .associateBy { it.card.agent.key }

    /** The cards' notifications that show, of every machine. */
    private fun all(): List<Shown> = manager.activeNotifications.mapNotNull { shownIn(it.notification.extras) }

    // No host has a space in it.
    private fun tag(host: String, agent: String) = "$host $agent"

    private fun cancel(shown: Shown) = manager.cancel(tag(shown.host, shown.card.agent.key), 0)

    /**
     * Posts [shown], which alerts as its channel does if [alert]: a change to
     * one that shows makes no sound, and stays on its channel. [channel] is
     * the channel of one posted without an alert, when it is not the
     * channel it shows on.
     */
    private fun post(shown: Shown, alert: Boolean = false, channel: String? = null) {
        val (host, card) = shown
        val text = notificationText(card)
        val extras = Bundle().apply { putString(EXTRA_SHOWN, wire.encodeToString(Shown.serializer(), shown)) }
        val tag = tag(host, card.agent.key)
        val channel = when {
            shown.quiet -> SILENT_CHANNEL
            alert -> channelOf(host, card)
            channel != null -> channel
            else -> manager.activeNotifications.find { it.tag == tag }?.notification?.channelId ?: channelOf(host, card)
        }
        val built = Notification.Builder(context, channel)
            .setSmallIcon(R.drawable.notification)
            .setOnlyAlertOnce(!alert)
            .setContentIntent(
                PendingIntent.getActivity(
                    context,
                    0,
                    Intent(context, MainActivity::class.java).setData(uri(host, card.id)).putExtra(EXTRA_HOST, host).putExtra(EXTRA_CARD, card.id).putExtra(EXTRA_INBOX, true),
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
                ),
            )
            .setContentTitle(agentTitle(card.agent))
            .setSubText(placeLine(host, card.agent))
            .setContentText(shown.result ?: text)
            .setStyle(Notification.BigTextStyle().bigText(listOfNotNull(shown.result, text).joinToString("\n\n")))
            .setWhen(shown.posted)
            .addExtras(extras)
        shown.buttons.forEachIndexed { i, button -> built.addAction(action(shown, i, button)) }
        manager.notify(tag, 0, built.build())
    }

    private fun action(shown: Shown, index: Int, button: Button): Notification.Action {
        val intent = Intent(context, PressReceiver::class.java)
            .setData(uri(shown.host, shown.card.id, index.toString()))
            .putExtra(EXTRA_BUTTON, index)
            .putExtra(EXTRA_SHOWN, wire.encodeToString(Shown.serializer(), shown))
        // Android writes the typed text into the intent.
        val mutable = if (button.typed) PendingIntent.FLAG_MUTABLE else PendingIntent.FLAG_IMMUTABLE
        val action = Notification.Action.Builder(
            null as Icon?,
            button.label,
            PendingIntent.getBroadcast(context, 0, intent, PendingIntent.FLAG_UPDATE_CURRENT or mutable),
        ).setAuthenticationRequired(true)
        if (button.typed) action.addRemoteInput(RemoteInput.Builder(INPUT_TEXT).setLabel(button.label).build())
        return action.build()
    }

    /** Tells one intent from another: Android takes two that differ only in their extras for the same. */
    private fun uri(vararg parts: String): Uri =
        Uri.Builder().scheme("inbox").apply { parts.forEach(::appendPath) }.build()

    companion object {
        /** The notification in [extras], or null for one an earlier version of the app posted that this one can't read. */
        fun shownIn(extras: Bundle?): Shown? = extras?.getString(EXTRA_SHOWN)?.let {
            try {
                wire.decodeFromString(Shown.serializer(), it)
            } catch (_: SerializationException) {
                null
            }
        }
    }
}

/** The name of the sound [sound], as Android's settings show it. */
fun soundTitle(context: Context, sound: String?): String =
    if (sound == null) "Android default" else RingtoneManager.getRingtone(context, Uri.parse(sound))?.getTitle(context) ?: "Unknown"
