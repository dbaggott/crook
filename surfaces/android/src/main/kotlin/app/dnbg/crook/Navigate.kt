package app.dnbg.crook

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.drawable.Drawable
import android.widget.Toast
import androidx.core.net.toUri

private const val HERDR = "dev.herdr.app"

/** Runs a navigate action of [agent]'s, on the machine [host]. */
fun navigate(context: Context, host: String, agent: Agent, target: Target) {
    if (target.url != null) openLink(context, target.url) else jump(context, host, agent)
}

/** Opens a web link. */
fun openLink(context: Context, url: String) {
    try {
        context.startActivity(Intent(Intent.ACTION_VIEW, url.toUri()))
    } catch (_: ActivityNotFoundException) {
        say(context, "No app opens $url")
    }
}

/** The Herdr app's own icon, which Jump wears, or null when the app is not installed. */
fun herdrIcon(context: Context): Drawable? = try {
    context.packageManager.getApplicationIcon(HERDR)
} catch (_: PackageManager.NameNotFoundException) {
    null
}

/** Opens the Herdr app, which has no link to one agent, and says which agent to look for. */
private fun jump(context: Context, host: String, agent: Agent) {
    val herdr = context.packageManager.getLaunchIntentForPackage(HERDR)
    if (herdr == null) {
        say(context, "The Herdr app is not installed on this phone")
        return
    }
    context.startActivity(herdr)
    say(context, "Look for ${agentTitle(agent)}\n${placeLine(host, agent)}")
}

// A toast stays in view over the app it opened.
private fun say(context: Context, text: String) = Toast.makeText(context, text, Toast.LENGTH_LONG).show()
