package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class MachineHelpTest {
    private fun glyphs(fault: Fault, phone: Boolean? = null): String = marks(fault, phone).values.joinToString("") { it.glyph }

    @Test
    fun `what a machine answered with marks every need before the broken one up`() {
        assertEquals("✓✓✗??", glyphs(Fault.UNPUBLISHED))
        assertEquals("✓✓✓✗?", glyphs(Fault.SERVER))
        assertEquals("✓✓✓✗?", glyphs(Fault.STUCK))
        assertEquals("✓✓✓✓✗", glyphs(Fault.HERDR))
        assertEquals("✓✓✓✓?", glyphs(Fault.REFUSED))
        assertEquals("✓✓???", glyphs(Fault.STRANGER))
    }

    @Test
    fun `no answer blames nothing past the phone`() {
        assertEquals("?????", glyphs(Fault.SILENT))
        // A firewall that drops connections to a port nothing is published at looks like a machine that is off.
        assertEquals("✓????", glyphs(Fault.SILENT, phone = true))
        assertEquals(true, hintText(Fault.SILENT, phone = true)?.contains("firewall"))
        assertEquals("✗????", glyphs(Fault.NAME, phone = false))
        // Tailscale resolves a machine that is off, so a name that doesn't resolve is the name's fault.
        assertEquals("✓????", glyphs(Fault.NAME, phone = true))
        assertEquals("✓????", glyphs(Fault.UNKNOWN, phone = true))
    }

    @Test
    fun `a hint the checklist says already is left out`() {
        assertNull(hintText(Fault.HERDR, phone = null))
        assertEquals(true, hintText(Fault.SILENT, phone = false)?.startsWith("No machine answers"))
    }

    private val up = Machine("cremini", link = Link.Reachable)
    private fun failed(fault: Fault, host: String = "enoki") = Machine(host, link = Link.Failed("", fault))

    @Test
    fun `the phone is on the tailnet once any machine answers, whatever its VPN`() {
        assertEquals(true, phoneOnTailnet(listOf(up, failed(Fault.SILENT)), onVpn = { false }))
        assertEquals(true, phoneOnTailnet(listOf(failed(Fault.HERDR), failed(Fault.SILENT, "the-potato")), onVpn = { false }))
    }

    @Test
    fun `when nothing answers, the phone's own VPN decides, and without it how many failed`() {
        val one = listOf(failed(Fault.SILENT))
        val two = listOf(failed(Fault.SILENT), failed(Fault.NAME, "cremini"))
        assertEquals(false, phoneOnTailnet(one, onVpn = { false }))
        assertNull(phoneOnTailnet(two, onVpn = { true }))
        assertNull(phoneOnTailnet(one, onVpn = { null }))
        assertEquals(false, phoneOnTailnet(two, onVpn = { null }))
    }

    @Test
    fun `a machine still connecting leaves the phone untold, and its VPN unasked`() {
        val machines = listOf(failed(Fault.SILENT), Machine("cremini"))
        assertNull(phoneOnTailnet(machines, onVpn = { error("asked") }))
    }
}
