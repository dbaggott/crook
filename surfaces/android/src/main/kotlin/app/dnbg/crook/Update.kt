package app.dnbg.crook

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.content.pm.PackageInstaller.SessionParams
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.core.content.IntentCompat
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runInterruptible
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Request

/** The version of a release, X.Y.Z. */
data class Release(val major: Int, val minor: Int, val patch: Int) : Comparable<Release> {
    override fun compareTo(other: Release) = compareValuesBy(this, other, Release::major, Release::minor, Release::patch)
    override fun toString() = "$major.$minor.$patch"

    companion object {
        private val FORM = Regex("""(\d{1,4})\.(\d{1,4})\.(\d{1,4})""")

        /** The release [version] names, or null for a build that is not one, such as dev. */
        fun of(version: String?): Release? =
            version?.let(FORM::matchEntire)?.destructured?.let { (major, minor, patch) -> Release(major.toInt(), minor.toInt(), patch.toInt()) }
    }
}

/** The newest release that one of [machines] runs, when it is newer than the app, of version [app], or null, as always for an app that is no release. */
fun updateFor(app: String, machines: List<Machine>): Release? {
    val own = Release.of(app) ?: return null
    return machines.mapNotNull { Release.of(it.crookVersion) }.maxOrNull()?.takeIf { it > own }
}

/** How far the app's update is. */
sealed interface Updating {
    data object No : Updating
    /** [part] of it is here, from 0 to 1, or null when GitHub did not say how large it is. */
    data class Downloading(val part: Float?) : Updating
    /** Android has it. It ends the app to put the new one in its place. */
    data object Installing : Updating
    /** Android waits for the operator to allow it. */
    data object Asking : Updating
    data class Failed(val reason: String) : Updating
}

/** Puts a release of the app from GitHub in this one's place, through Android's installer, which takes only one signed with the same key. */
class Updater(
    private val context: Context,
    private val scope: CoroutineScope,
    private val http: OkHttpClient,
    private val releases: HttpUrl = "https://github.com/dbaggott/crook/releases/download/".toHttpUrl(),
) {
    private val state = MutableStateFlow<Updating>(Updating.No)
    val updating: StateFlow<Updating> = state.asStateFlow()

    private val questions = Channel<Intent>(Channel.CONFLATED)

    /** Android's screens that ask the operator to allow an update, each to be opened once the app is in front. */
    val asks: Flow<Intent> = questions.receiveAsFlow()

    /** Android's session of the last update, whose status alone counts. */
    @Volatile private var current = -1

    private val installer get() = context.packageManager.packageInstaller

    fun update(to: Release) {
        if (state.value is Updating.Downloading || state.value == Updating.Installing) return
        state.value = Updating.Downloading(null)
        scope.launch {
            try {
                runInterruptible(Dispatchers.IO) { fetch(to) }
            } catch (e: IOException) {
                state.value = Updating.Failed(e.text())
            } catch (e: SecurityException) {
                refused(e)
            } catch (e: IllegalStateException) {
                refused(e)
            }
        }
    }

    /** Android's installer takes no app from this one, as where the phone's policy forbids it. */
    private fun refused(e: RuntimeException) {
        state.value = Updating.Failed("Android refused it: ${e.message ?: e.javaClass.simpleName}")
    }

    /** Hands [to] to Android as it arrives, so that the app keeps no copy. */
    private fun fetch(to: Release) {
        // Those of updates that ended with the app, or that the operator left unanswered.
        installer.mySessions.forEach { installer.abandonSession(it.sessionId) }
        val params = SessionParams(SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(context.packageName)
            setRequireUserAction(SessionParams.USER_ACTION_NOT_REQUIRED)
        }
        val id = installer.createSession(params)
        current = id
        installer.openSession(id).use { session ->
            var whole = false
            try {
                download(to, session)
                whole = true
            } finally {
                if (!whole) session.abandon()
            }
            state.value = Updating.Installing
            session.commit(statusSender(id))
        }
    }

    private fun download(to: Release, session: PackageInstaller.Session) {
        val url = releases.newBuilder().addPathSegment("v$to").addPathSegment("crook.apk").build()
        http.newCall(Request.Builder().url(url).build()).execute().use { answer ->
            if (!answer.isSuccessful) throw IOException("GitHub answered HTTP ${answer.code} for crook $to")
            val length = answer.body.contentLength()
            session.openWrite("crook.apk", 0, length).use { out ->
                val buffer = ByteArray(1 shl 16)
                var done = 0L
                val from = answer.body.byteStream()
                while (true) {
                    val read = from.read(buffer)
                    if (read < 0) break
                    out.write(buffer, 0, read)
                    done += read
                    if (length > 0) state.value = Updating.Downloading(done.toFloat() / length)
                }
                session.fsync(out)
            }
        }
    }

    // Mutable, since Android adds the status to it.
    private fun statusSender(id: Int) = PendingIntent.getBroadcast(
        context, id, Intent(context, UpdateReceiver::class.java), PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE,
    ).intentSender

    /** Takes what Android's installer says of the update. Of one that worked the app hears nothing, since it has ended by then. */
    fun told(status: Intent) {
        if (status.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -1) != current) return
        val message = status.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE)
        when (status.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                state.value = Updating.Asking
                IntentCompat.getParcelableExtra(status, Intent.EXTRA_INTENT, Intent::class.java)?.let(questions::trySend)
            }
            PackageInstaller.STATUS_SUCCESS -> state.value = Updating.No
            // The operator said no, or else Android's own check of the app did, which only the message tells apart.
            PackageInstaller.STATUS_FAILURE_ABORTED ->
                state.value = if (message == null || "INSTALL_FAILED_ABORTED" in message) Updating.No else Updating.Failed(message)
            PackageInstaller.STATUS_FAILURE_CONFLICT ->
                state.value = Updating.Failed("Android kept this app, since the release is signed with another key. An app you built yourself is updated by building it again.")
            else -> state.value = Updating.Failed(message ?: "Android did not say why")
        }
    }
}

class UpdateReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) = (context.applicationContext as InboxApp).updater.told(intent)
}

/** The app's version, and the button that updates it to [SettingsHandlers.update], with how far that is. */
@Composable
fun VersionRow(on: SettingsHandlers) {
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
        Text("Version", style = MaterialTheme.typography.bodyLarge)
        // The release's X.Y.Z, as `crook version` prints it, or dev for a build that is not a release.
        Muted(on.version)
        val to = on.update ?: return@Column
        when (val now = on.updating) {
            is Updating.Downloading -> {
                Muted("Downloading $to…", Modifier.padding(top = 8.dp, bottom = 4.dp))
                val bar = Modifier.fillMaxWidth()
                if (now.part == null) LinearProgressIndicator(bar) else LinearProgressIndicator({ now.part }, bar)
            }
            Updating.Installing -> Muted("Installing $to. The app closes for it; open it again if Android doesn't.", Modifier.padding(top = 8.dp))
            Updating.No, Updating.Asking, is Updating.Failed -> {
                if (now is Updating.Failed) {
                    Text("Could not update: ${now.reason}", Modifier.padding(top = 8.dp), MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                }
                TextButton({ on.onUpdate(to) }, contentPadding = PaddingValues(0.dp)) { Text("Update to $to") }
            }
        }
    }
}
