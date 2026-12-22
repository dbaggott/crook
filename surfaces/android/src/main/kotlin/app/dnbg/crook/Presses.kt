package app.dnbg.crook

import android.app.RemoteInput
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import androidx.work.CoroutineWorker
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.OutOfQuotaPolicy
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import java.io.File
import java.io.IOException
import java.util.UUID
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException

/** A press made on a notification of [card] of [host]: [action], of the ask [ask] or of the card. */
@Serializable
data class NotificationPress(
    val host: String,
    val card: Item,
    val ask: String? = null,
    val action: Action,
    /** The button's label. */
    val label: String,
    /** What the operator typed. */
    val text: String? = null,
    /** The option it answers with. */
    val option: String? = null,
) {
    /** What the press sends. */
    val input: Input
        get() = when (action.input) {
            "answers", "choices" -> Input(answers = listOf(Answer(ask!!, text?.takeIf { option == null }, option)))
            else -> Input(text = text)
        }
}

/**
 * The presses made on notifications, each in a file of [folder] from the press
 * to its result. Android may end the app at any time and then start the press's
 * job again, so the file's name says whether the press was sent, and one that
 * was is never sent again.
 */
class NotificationPresses(private val folder: File, private val inbox: Inbox, private val notifications: Notifications) {
    /** Keeps a press, and returns the id to [run] it by. Throws IOException when it can't be kept, and then it is not sent. */
    fun accept(press: NotificationPress): String {
        val id = UUID.randomUUID().toString()
        if (!folder.mkdirs() && !folder.isDirectory) throw IOException("could not make $folder")
        ready(id).replace(wire.encodeToString(NotificationPress.serializer(), press))
        return id
    }

    /** Drops the press [id], which was kept and is not to be sent. */
    fun drop(id: String) {
        ready(id).delete()
    }

    /** The ids of the presses kept and not yet run, such as those of an app that Android ended. */
    fun waiting(): List<String> =
        folder.listFiles().orEmpty().map { it.name }.filter { it.endsWith(".ready") || it.endsWith(".sent") }.map { it.substringBeforeLast('.') }

    /** Sends the press [id], unless an earlier run did, and shows what came of it. */
    suspend fun run(id: String) {
        val first = ready(id).renameTo(sent(id))
        if (!sent(id).exists()) return
        val press = try {
            wire.decodeFromString(NotificationPress.serializer(), sent(id).readText())
        } catch (_: SerializationException) {
            // Kept by an earlier version of the app, and sent or not: nothing can say which card it was on.
            sent(id).delete()
            return
        }
        val outcome = if (first) {
            inbox.send(press)
        } else {
            Outcome.Lost("Android stopped the app before the answer came").also { inbox.ended(press, it) }
        }
        notifications.end(press.host, press.card, press.label, outcome)
        sent(id).delete()
    }

    private fun ready(id: String) = File(folder, "$id.ready")
    private fun sent(id: String) = File(folder, "$id.sent")
}

/** Gets the press of a notification's button, once the phone is unlocked. */
class PressReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val app = context.applicationContext as InboxApp
        val shown = Notifications.shownIn(intent.extras) ?: return
        val button = shown.buttons.getOrNull(intent.getIntExtra(EXTRA_BUTTON, -1)) ?: return
        if (button.action.id == SNOOZE) return app.snooze(shown)
        val text = if (button.typed) RemoteInput.getResultsFromIntent(intent)?.getCharSequence(INPUT_TEXT)?.toString() ?: return else null
        val press = NotificationPress(shown.host, shown.card, button.ask, button.action, button.label, text, button.option)
        // Kept before the notification says it runs, so that a press that can't be kept says so.
        val id = try {
            app.presses.accept(press)
        } catch (e: IOException) {
            val failed = Outcome.Failed("could not keep the press: ${e.text()}")
            app.inbox.touched(shown.host, shown.card, button.action)
            app.launch { app.inbox.ended(press, failed) }
            return app.notifications.end(shown.host, shown.card, button.label, failed)
        }
        if (!app.notifications.begin(shown, button)) return app.presses.drop(id)
        app.inbox.touched(shown.host, shown.card, button.action)
        app.inbox.running(shown.host, shown.card)
        PressWorker.start(context, id)
    }
}

/** Runs one press. It never asks to be run again, and [NotificationPresses] covers Android doing so by itself. */
class PressWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
    override suspend fun doWork(): Result {
        (applicationContext as InboxApp).presses.run(inputData.getString(ID)!!)
        return Result.success()
    }

    companion object {
        const val ID = "press"

        /** Runs the press [id]. A receiver's own time is too short for a merge. */
        fun start(context: Context, id: String) {
            WorkManager.getInstance(context).enqueueUniqueWork(
                "press $id",
                androidx.work.ExistingWorkPolicy.KEEP,
                OneTimeWorkRequestBuilder<PressWorker>()
                    .setInputData(workDataOf(ID to id))
                    .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST)
                    .build(),
            )
        }
    }
}
