package dev.dnbg.inbox

import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeoutOrNull

/** Firebase's way in: it starts the app for a push, or when the phone's push token changed. */
class PushService : FirebaseMessagingService() {
    private val app get() = application as InboxApp

    override fun onMessageReceived(message: RemoteMessage) {
        message.data["push"]?.let(app::receive)
    }

    // Firebase threw waiting events away, so the notifications can be missing
    // or out of date until the app reads every list.
    override fun onDeletedMessages() = app.notifications.missed()

    // Android lets the app run for only so long here. A machine not reached by
    // then is told when the app is next opened.
    override fun onNewToken(token: String) {
        runBlocking { withTimeoutOrNull(10.seconds) { app.inbox.register() } }
    }
}
