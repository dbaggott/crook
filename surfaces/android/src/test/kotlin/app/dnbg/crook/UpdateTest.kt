package app.dnbg.crook

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import androidx.test.core.app.ApplicationProvider
import java.io.IOException
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import okhttp3.OkHttpClient
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class UpdateTest {
    private val web = MockWebServer().also { it.start() }
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val updater by lazy { Updater(context, CoroutineScope(Dispatchers.Default), OkHttpClient(), web.url("/download/")) }

    @After
    fun close() = web.close()

    private fun machine(version: String) = Machine(version, ItemList(PROTOCOL_VERSION, version, emptyList()), link = Link.Reachable)

    private fun wait(until: (Updating) -> Boolean) = runBlocking { withTimeout(10.seconds) { updater.updating.first(until) } }

    private fun status(status: Int, session: Int = context.packageManager.packageInstaller.mySessions.single().sessionId) = Intent()
        .putExtra(PackageInstaller.EXTRA_STATUS, status)
        .putExtra(PackageInstaller.EXTRA_SESSION_ID, session)

    private fun installing() {
        web.enqueue(MockResponse.Builder().body("an app").build())
        updater.update(Release(7, 22, 0))
        wait { it == Updating.Installing }
    }

    @Test
    fun `the update is to the newest release a machine runs, by number`() {
        assertEquals(Release(7, 10, 0), updateFor("7.9.1", listOf(machine("7.9.2"), machine("7.10.0"), machine("dev"))))
        assertNull(updateFor("7.10.0", listOf(machine("7.10.0"), machine("7.9.0"))))
        assertNull(updateFor("7.10.0", emptyList()))
    }

    @Test
    fun `a build that is no release is offered no update, and no release is made of what a machine says otherwise`() {
        assertNull(updateFor("dev", listOf(machine("7.10.0"))))
        assertNull(updateFor("7.10.0", listOf(machine("8.0.0/../../evil"), machine("8.0"), machine("99999999999.0.0"))))
    }

    @Test
    fun `a machine of a newer protocol still says its version, also when its cards moved`() {
        for ((code, body) in listOf(200 to """"lists":[]""", 404 to """"result":"error","message":"no request GET /v3/cards"""")) {
            web.enqueue(MockResponse.Builder().code(code).setHeader("Server", "crook/8.0.0").body("""{"protocolVersion":${PROTOCOL_VERSION + 1},$body}""").build())
            val failure = assertThrows(IOException::class.java) { runBlocking { HttpServer(web.url("/")).cards() } } as NotServing
            assertEquals(Fault.VERSION, failure.fault)
            assertEquals("8.0.0", failure.crookVersion)
        }
    }

    @Test
    fun `an answer that is not from crook names no version`() {
        web.enqueue(MockResponse.Builder().code(502).setHeader("Server", "nginx/1.29.0").build())
        val failure = assertThrows(IOException::class.java) { runBlocking { HttpServer(web.url("/")).cards() } } as NotServing
        assertNull(failure.crookVersion)
    }

    @Test
    fun `an update downloads that release's app and hands it to Android`() {
        installing()
        assertEquals("/download/v7.22.0/crook.apk", web.takeRequest().url.encodedPath)
    }

    @Test
    fun `a release that can't be downloaded says why, and leaves nothing with Android`() {
        web.enqueue(MockResponse.Builder().code(404).build())
        updater.update(Release(7, 22, 0))
        val failed = wait { it is Updating.Failed } as Updating.Failed
        assertEquals("GitHub answered HTTP 404 for crook 7.22.0", failed.reason)
        assertTrue(context.packageManager.packageInstaller.mySessions.isEmpty())
    }

    @Test
    fun `Android's question is kept until the app is in front, and refusing it offers the update again`() {
        installing()
        val question = Intent("ask")
        updater.told(status(PackageInstaller.STATUS_PENDING_USER_ACTION).putExtra(Intent.EXTRA_INTENT, question))
        assertEquals(Updating.Asking, updater.updating.value)
        assertEquals("ask", runBlocking { withTimeout(10.seconds) { updater.asks.first() } }.action)
        updater.told(status(PackageInstaller.STATUS_FAILURE_ABORTED))
        assertEquals(Updating.No, updater.updating.value)
    }

    @Test
    fun `a failed install says why, and one of an earlier update says nothing`() {
        installing()
        updater.told(status(PackageInstaller.STATUS_FAILURE_ABORTED, session = -5))
        assertEquals(Updating.Installing, updater.updating.value)
        updater.told(status(PackageInstaller.STATUS_FAILURE).putExtra(PackageInstaller.EXTRA_STATUS_MESSAGE, "no room"))
        assertEquals(Updating.Failed("no room"), updater.updating.value)
        updater.told(status(PackageInstaller.STATUS_FAILURE_ABORTED).putExtra(PackageInstaller.EXTRA_STATUS_MESSAGE, "INSTALL_FAILED_VERIFICATION_FAILURE"))
        assertEquals(Updating.Failed("INSTALL_FAILED_VERIFICATION_FAILURE"), updater.updating.value)
        updater.told(status(PackageInstaller.STATUS_FAILURE_CONFLICT))
        assertTrue((updater.updating.value as Updating.Failed).reason.contains("another key"))
    }
}
