package dev.dnbg.inbox

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.getValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        val inbox = (application as InboxApp).inbox
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) { inbox.follow() }
        }
        setContent {
            val machines by inbox.machines.collectAsStateWithLifecycle()
            InboxTheme {
                InboxScreen(machines, inbox::add, inbox::remove, Handlers(inbox::press, inbox::draft, inbox::fill, inbox::snooze, inbox::dismiss))
            }
        }
    }
}
