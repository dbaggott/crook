package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment

@RunWith(RobolectricTestRunner::class)
class DebugLabelTest {
    @Test
    fun `the debug build is labelled Crook Dev, apart from the released Crook`() {
        val context = RuntimeEnvironment.getApplication()
        assertEquals("Crook Dev", context.packageManager.getApplicationLabel(context.applicationInfo))
    }
}
