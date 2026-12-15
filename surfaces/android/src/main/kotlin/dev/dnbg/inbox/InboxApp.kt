package dev.dnbg.inbox

import android.app.Application
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.MainScope
import okhttp3.OkHttpClient

/** Holds the inbox, so that a press outlives the screen it was made on. */
class InboxApp : Application(), CoroutineScope by MainScope() {
    val inbox by lazy {
        val http = OkHttpClient()
        Inbox(Store(File(filesDir, "inbox.json")), this) { host -> HttpServer.at(host, http) }
    }
}
