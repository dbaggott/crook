package dev.dnbg.inbox

import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class StoreTest {
    @get:Rule
    val folder = TemporaryFolder()

    @Test
    fun `cards this version can't read are dropped, and their machine is kept`() {
        val file = folder.root.resolve("inbox.json")
        file.writeText(
            """
            {"machines": [
              {"host": "enoki", "cards": "{\"version\": 2, \"items\": []}", "readAt": 1},
              {"host": "cremini", "cards": "{\"version\": 1, \"items\": [{\"id\": \"t1\"}]}", "readAt": 1},
              {"host": "morel", "cards": "{\"version\": 1, \"items\": []}", "readAt": 1}
            ]}
            """,
        )
        assertEquals(
            Saved(listOf(SavedMachine("enoki"), SavedMachine("cremini"), SavedMachine("morel", ItemList(items = emptyList()), readAt = 1))),
            Store(file).load(),
        )
    }
}
