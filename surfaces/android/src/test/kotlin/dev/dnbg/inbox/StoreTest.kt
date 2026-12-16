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
              {"host": "enoki", "cards": "{\"version\": 1, \"items\": []}", "readAt": 1},
              {"host": "cremini", "cards": "{\"version\": 2, \"items\": [{\"id\": \"t1\"}]}", "readAt": 1},
              {"host": "morel", "cards": "{\"version\": 2, \"items\": []}", "readAt": 1}
            ]}
            """,
        )
        assertEquals(
            Saved(listOf(SavedMachine("enoki"), SavedMachine("cremini"), SavedMachine("morel", ItemList(items = emptyList()), readAt = 1))),
            Store(file).load(),
        )
    }

    @Test
    fun `snoozes and what was not sent outlive the app`() {
        val store = Store(folder.root.resolve("inbox.json"))
        val saved = Saved(
            listOf(
                SavedMachine(
                    "enoki",
                    unsent = listOf(Unsent(1, "plugins", null, "answer", "Answer", answers = listOf(Given("k", "Which size?", option = "Large")), reason = "stale")),
                    snoozes = listOf(Snooze("t1:2:w3:turn", "t1", blocked = false, until = 5)),
                ),
            ),
        )
        store.save(saved)
        assertEquals(saved, store.load())
    }
}
