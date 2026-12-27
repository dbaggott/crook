package app.dnbg.crook

import android.app.Application
import android.app.UiModeManager
import android.content.Context
import android.util.Log
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import java.io.File
import java.io.IOException
import java.security.GeneralSecurityException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.io.encoding.Base64
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import okhttp3.OkHttpClient

/** Holds the inbox and its notifications, so that a press outlives the screen it was made on. */
class InboxApp : Application(), CoroutineScope by MainScope() {
    private val phone by lazy { Phone.load(File(filesDir, "phone.json")) }

    val settings by lazy { SettingsStore(File(filesDir, "settings.json")) }

    val notifications: Notifications by lazy {
        Notifications(
            this,
            settings = { settings.settings.value },
            quietUntil = { inbox.quietUntil(settings.settings.value.awayAfter) },
            wakeAt = { QuietWorker.start(this, it) },
            knows = inbox::knows,
            alerted = inbox::know,
        )
    }

    private val http by lazy { OkHttpClient() }

    val version: String by lazy { packageManager.getPackageInfo(packageName, 0).versionName.orEmpty() }

    val updater by lazy { Updater(this, this, http) }

    val inbox by lazy {
        Inbox(Store(File(filesDir, "inbox.json")), this, pushes = pushes) { host -> HttpServer.at(host, http) }
    }

    val assistants by lazy { Assistants(this, { inbox.machines.value.map { it.host } }) { host -> HttpServer.at(host, http) } }

    val presses by lazy { NotificationPresses(File(filesDir, "presses"), inbox, notifications) }

    private val pushes = object : Pushes {
        override val phone get() = this@InboxApp.phone.id

        override suspend fun registration(): RegisterRequest? {
            // A build without a Firebase config has no pushes.
            if (FirebaseApp.getApps(this@InboxApp).isEmpty()) return null
            return RegisterRequest(phone, pushToken(), Base64.encode(this@InboxApp.phone.publicKey))
        }

        override fun listed(host: String, list: ItemList) = notifications.listed(host, list)

        override fun undone(host: String, card: Item, listed: Item?, time: Long, action: Action, outcome: Outcome) =
            notifications.undone(host, card, listed, time, action.label, outcome)

        override fun removed(host: String) = notifications.forget(host)
    }

    override fun onCreate() {
        super.onCreate()
        // Android forgets it when the app is installed again.
        applyTheme(settings.settings.value.theme)
        // Presses that Android ended the app in the middle of.
        presses.waiting().forEach { PressWorker.start(this, it) }
        // The app's own lifecycle, which a screen that turns does not stop.
        launch { ProcessLifecycleOwner.get().lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) { inbox.follow() } }
    }

    /** Has Android draw the app, its windows included, in [theme]. Android keeps it from then on. */
    fun applyTheme(theme: Theme) {
        val mode = when (theme) {
            Theme.SYSTEM -> UiModeManager.MODE_NIGHT_AUTO
            Theme.LIGHT -> UiModeManager.MODE_NIGHT_NO
            Theme.DARK -> UiModeManager.MODE_NIGHT_YES
        }
        getSystemService(UiModeManager::class.java).setApplicationNightMode(mode)
    }

    /** Opens a push, the base64 of a sealed [Event], and applies it. */
    fun receive(data: String) {
        val event = try {
            parseEvent(phone.open(Base64.decode(data)).decodeToString())
        } catch (e: GeneralSecurityException) {
            return unreadable(e)
        } catch (e: IllegalArgumentException) {
            // Not base64, not an event, or one of another version.
            return unreadable(e)
        }
        receive(event, inbox, notifications, this)
    }

    /** Snoozes the card of [shown] for as long as its Snooze says, from its notification. It makes no request. */
    fun snooze(shown: Shown) {
        notifications.remove(shown.host, shown.card.id)
        val until = inbox.snooze(shown.host, shown.card, shown.snooze, shown.time)
        SnoozeWorker.start(this, shown.host, shown.card.id, until)
    }

    private fun unreadable(e: Exception) {
        Log.w("Inbox", "a push could not be read", e)
    }
}

/**
 * Applies [event] to the machine it names, and ignores one from a machine the
 * app does not have. With the app in front, an event about the cards makes it
 * read that machine's list at once, in [scope], and a card notifies only if
 * that read fails. A card the operator [saw in the app][Machine.showed]
 * does not notify. A card's presence, its machine's and its peers', is applied
 * before its notification is decided, and when it changed any machine's, the
 * quiet is settled after.
 */
fun receive(event: Event, inbox: Inbox, notifications: Notifications, scope: CoroutineScope) {
    val machine = { inbox.machines.value.find { it.host.equals(event.machine, ignoreCase = true) } }
    val presences = { inbox.machines.value.map { it.presence to it.relayed } }
    val before = machine() ?: return
    val held = presences()
    val host = before.host
    inbox.heard(host, event)
    if (event.kind == Event.PRESENCE) return notifications.settleQuiet()
    val moved = presences() != held
    val snoozed = { machine()?.snoozes?.find { it.agent == event.about } }
    // Settling after the card's own notification plays one sound, not two: a card that sounds clears the quiet marks.
    val settle = { if (moved) notifications.settleQuiet() }
    val seen = { machine()?.showed(event) == true }
    if (!inbox.inFront(host)) {
        if (!seen()) notifications.apply(host, event, snoozed())
        return settle()
    }
    scope.launch {
        if (!inbox.readNow(host) && event.kind == Event.CARD && !seen()) notifications.apply(host, event, snoozed())
        settle()
    }
}

/**
 * Ends the snooze of the card [id] of [host] if its time is up: with the app in
 * front, the card is back in the queue, and otherwise it notifies. A snooze of
 * a request that holds no card, its agent's own turn running, posts nothing:
 * the request's next card alerts.
 */
fun snoozeUp(host: String, id: String, inbox: Inbox, notifications: Notifications) {
    val snooze = inbox.takeSnooze(host, id) ?: return
    if (!inbox.inFront(host) && snooze.card != null) notifications.snoozeUp(host, snooze.card, snooze.time)
}

/** Ends a snooze whose time is up: with the app in front, its card is back in the queue, and otherwise it notifies. */
class SnoozeWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
    override suspend fun doWork(): Result {
        val app = applicationContext as InboxApp
        snoozeUp(inputData.getString(HOST)!!, inputData.getString(CARD)!!, app.inbox, app.notifications)
        return Result.success()
    }

    companion object {
        private const val HOST = "host"
        private const val CARD = "card"

        /** Forgets the end of the snooze of [card] of [host], which ended early. */
        fun cancel(context: Context, host: String, card: String) {
            WorkManager.getInstance(context).cancelUniqueWork("snooze $host $card")
        }

        /** Ends the snooze of [card] of [host] at [until], in Unix milliseconds, without the network. */
        fun start(context: Context, host: String, card: String, until: Long) {
            WorkManager.getInstance(context).enqueueUniqueWork(
                "snooze $host $card",
                ExistingWorkPolicy.REPLACE,
                OneTimeWorkRequestBuilder<SnoozeWorker>()
                    .setInputData(workDataOf(HOST to host, CARD to card))
                    .setInitialDelay(maxOf(0, until - System.currentTimeMillis()), TimeUnit.MILLISECONDS)
                    .build(),
            )
        }
    }
}

/** Settles the quiet when the machines' presence ends it without a word, which no event says. */
class QuietWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
    override suspend fun doWork(): Result {
        (applicationContext as InboxApp).notifications.settleQuiet()
        return Result.success()
    }

    companion object {
        /** Settles the quiet at [at], in Unix milliseconds, in place of any time asked for before. */
        fun start(context: Context, at: Long) {
            WorkManager.getInstance(context).enqueueUniqueWork(
                "quiet",
                ExistingWorkPolicy.REPLACE,
                OneTimeWorkRequestBuilder<QuietWorker>()
                    .setInitialDelay(maxOf(0, at - System.currentTimeMillis()), TimeUnit.MILLISECONDS)
                    .build(),
            )
        }
    }
}

private suspend fun pushToken(): String = suspendCancellableCoroutine { waiting ->
    FirebaseMessaging.getInstance().token
        .addOnSuccessListener { waiting.resume(it) }
        .addOnFailureListener { waiting.resumeWithException(IOException(it.message, it)) }
}
