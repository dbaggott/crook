package app.dnbg.crook

import android.Manifest
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Bundle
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
        setContent {
            val machines by inbox.machines.collectAsStateWithLifecycle()
            InboxTheme {
                InboxScreen(
                    machines,
                    inbox::add,
                    inbox::remove,
                    Handlers(inbox::press, inbox::draft, inbox::fill, snooze, inbox::dismiss, inbox::refreshed, inbox::refresh),
                    onReplace = inbox::replace,
                    notifying = notifying,
                    onVpn = ::onVpn,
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

    /** Whether the app's own traffic goes through a VPN: with no network, it goes through none. */
    private fun onVpn(): Boolean? {
        val connectivity = getSystemService(ConnectivityManager::class.java) ?: return null
        val network = connectivity.activeNetwork ?: return false
        return connectivity.getNetworkCapabilities(network)?.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
    }
}
