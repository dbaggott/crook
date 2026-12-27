package app.dnbg.crook

import android.Manifest
import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Bundle
import android.provider.Settings as AndroidSettings
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private val app get() = application as InboxApp

    /** Whether Android shows the app's notifications, as of the last time the app came to the front. */
    private var notifying by mutableStateOf(true)

    /** Asks the screen for its Inbox tab once for each notification that opened the app. */
    private val showInbox = Channel<Unit>(Channel.CONFLATED)

    private val askToNotify = registerForActivityResult(ActivityResultContracts.RequestPermission()) { notifying = app.notifications.allowed }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        val inbox = app.inbox
        if (savedInstanceState == null && Build.VERSION.SDK_INT >= 33 && !app.notifications.allowed) {
            askToNotify.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        // A screen that turned was opened before, by its intent then.
        if (savedInstanceState == null) opened(intent)
        val snooze = { host: String, item: Item, millis: Long ->
            app.notifications.remove(host, item.id)
            val until = inbox.snooze(host, item, millis)
            if (until != UNTIL_CHANGED) SnoozeWorker.start(this, host, item.id, until)
        }
        val wake = { host: String, id: String ->
            inbox.wake(host, id)
            SnoozeWorker.cancel(this, host, id)
        }
        val settings = app.settings
        val updater = app.updater
        // Android opens a screen only for an app in front.
        lifecycleScope.launch { repeatOnLifecycle(Lifecycle.State.RESUMED) { updater.asks.collect(::startActivity) } }
        setContent {
            val machines by inbox.machines.collectAsStateWithLifecycle()
            val chosen by settings.settings.collectAsStateWithLifecycle()
            val front by inbox.frontSince.collectAsStateWithLifecycle()
            val updating by updater.updating.collectAsStateWithLifecycle()
            InboxTheme {
                InboxScreen(
                    machines,
                    inbox::add,
                    { host -> inbox.remove(host); change { it.without(host) } },
                    Handlers(inbox::press, inbox::draft, inbox::fill, snooze, inbox::dismiss, inbox::refreshed, inbox::refresh, wake, inbox::dismiss, inbox::react),
                    app.assistants,
                    onReplace = { host, to -> inbox.replace(host, to); change { it.renamed(host, to) } },
                    notifying = notifying,
                    onVpn = ::onVpn,
                    settings = SettingsHandlers(
                        chosen, ::change, ::moreSettings, { soundTitle(this, it) },
                        app.version, updateFor(app.version, machines), updating, updater::update,
                    ),
                    frontSince = front,
                    showInbox = remember { showInbox.receiveAsFlow() },
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        opened(intent)
    }

    private fun opened(intent: Intent) {
        if (intent.getBooleanExtra(EXTRA_INBOX, false)) showInbox.trySend(Unit)
    }

    override fun onStart() {
        super.onStart()
        app.notifications.opened()
        app.notifications.settled(app.inbox.machines.value.map { it.host })
        notifying = app.notifications.allowed
    }

    private fun change(to: (Settings) -> Settings) {
        val was = app.settings.settings.value
        val now = app.settings.change(to)
        if (now.theme != was.theme) app.applyTheme(now.theme)
        app.notifications.settled(app.inbox.machines.value.map { it.host })
        // The switch and "Away after" move when the quiet ends.
        app.notifications.settleQuiet()
        notifying = app.notifications.allowed
    }

    /** Opens Android's settings of the channel each sound's channel starts from, where vibration and the rest are chosen. */
    private fun moreSettings() {
        startActivity(
            Intent(AndroidSettings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
                .putExtra(AndroidSettings.EXTRA_APP_PACKAGE, packageName)
                .putExtra(AndroidSettings.EXTRA_CHANNEL_ID, CHANNEL),
        )
    }

    /** Whether the app's own traffic goes through a VPN: with no network, it goes through none. */
    private fun onVpn(): Boolean? {
        val connectivity = getSystemService(ConnectivityManager::class.java) ?: return null
        val network = connectivity.activeNetwork ?: return false
        return connectivity.getNetworkCapabilities(network)?.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
    }
}
