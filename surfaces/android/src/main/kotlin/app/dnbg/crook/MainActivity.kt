package app.dnbg.crook

import android.Manifest
import android.app.UiModeManager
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
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private val app get() = application as InboxApp

    /** Whether Android shows the app's notifications, as of the last time the app came to the front. */
    private var notifying by mutableStateOf(true)

    private val askToNotify = registerForActivityResult(ActivityResultContracts.RequestPermission()) { notifying = app.notifications.allowed }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        val inbox = app.inbox
        if (savedInstanceState == null && Build.VERSION.SDK_INT >= 33 && !app.notifications.allowed) {
            askToNotify.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) { inbox.follow() }
        }
        val snooze = { host: String, item: Item, millis: Long ->
            app.notifications.remove(host, item.id)
            SnoozeWorker.start(this, host, item.id, inbox.snooze(host, item, millis))
        }
        val settings = app.settings
        setContent {
            val machines by inbox.machines.collectAsStateWithLifecycle()
            val chosen by settings.settings.collectAsStateWithLifecycle()
            InboxTheme {
                InboxScreen(
                    machines,
                    inbox::add,
                    { host -> inbox.remove(host); settings.forget(host) },
                    Handlers(inbox::press, inbox::draft, inbox::fill, snooze, inbox::dismiss, inbox::refreshed, inbox::refresh),
                    onReplace = { host, to -> inbox.replace(host, to); settings.rename(host, to) },
                    notifying = notifying,
                    onVpn = ::onVpn,
                    settings = SettingsHandlers(chosen, ::change, ::chooseSound),
                )
            }
        }
    }

    override fun onStart() {
        super.onStart()
        // The open app reads every list, which says what was missed.
        app.notifications.opened()
        notifying = app.notifications.allowed
    }

    private fun change(to: (Settings) -> Settings) {
        val was = app.settings.settings.value
        val now = app.settings.change(to)
        if (now.theme != was.theme) applyTheme(now.theme)
        app.notifications.silenced(app.inbox.machines.value.map { it.host })
    }

    /** Has Android draw the app, its windows included, in [theme]. Android keeps it from then on. */
    private fun applyTheme(theme: Theme) {
        val mode = when (theme) {
            Theme.SYSTEM -> UiModeManager.MODE_NIGHT_AUTO
            Theme.LIGHT -> UiModeManager.MODE_NIGHT_NO
            Theme.DARK -> UiModeManager.MODE_NIGHT_YES
        }
        getSystemService(UiModeManager::class.java).setApplicationNightMode(mode)
    }

    /** Opens Android's settings of the channel that alerts, where its sound and vibration are chosen. */
    private fun chooseSound() {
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
