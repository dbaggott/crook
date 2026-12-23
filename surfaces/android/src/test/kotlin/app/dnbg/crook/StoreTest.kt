package app.dnbg.crook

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
              {"host": "cremini", "cards": "{\"protocolVersion\": 7, \"crookVersion\": \"dev\", \"items\": [{\"id\": \"t1\"}]}", "readAt": 1},
              {"host": "morel", "cards": "{\"protocolVersion\": 7, \"crookVersion\": \"dev\", \"items\": []}", "readAt": 1}
            ]}
            """,
        )
        assertEquals(
            Saved(listOf(SavedMachine("enoki"), SavedMachine("cremini"), SavedMachine("morel", ItemList(PROTOCOL_VERSION, "dev", items = emptyList()), readAt = 1))),
            Store(file).load(),
        )
    }

    @Test
    fun `snoozes, what was not sent, what presses said, presence and what the operator knows of outlive the app`() {
        val store = Store(folder.root.resolve("inbox.json"))
        val saved = Saved(
            listOf(
                SavedMachine(
                    "enoki",
                    unsent = listOf(Unsent(1, "plugins", null, "answer", "Answer", answers = listOf(Given("k", "Which size?", options = listOf("Large"))), reason = "stale")),
                    snoozes = listOf(
                        Snooze("t1:2:w3:turn", "t1", blocked = false, until = 5),
                        Snooze("t2:2:w3:turn", "t2", blocked = false, until = 5, card = Examples.list("item-list.json").items.first(), time = 4),
                        Snooze("t3:2:w4:turn", "t3", blocked = false, until = UNTIL_CHANGED, request = "t3:2:w3", digest = "5d1e7c42"),
                    ),
                    presence = Presence(present = false, until = 0, time = 3, input = 2, locked = true),
                    aware = mapOf("t3" to "t3:2:w3"),
                    said = listOf(Said(1, "t1:2:w3:turn", "plugins", "Merged into main.")),
                ),
            ),
        )
        store.save(saved)
        assertEquals(saved, store.load())
    }

    @Test
    fun `a file saved before presence carried its input still loads`() {
        val file = folder.root.resolve("inbox.json")
        file.writeText("""{"machines": [{"host": "enoki", "presence": {"present": true, "until": 9, "time": 3, "heard": 4}}], "opened": 2}""")
        assertEquals(Saved(listOf(SavedMachine("enoki", presence = Presence(present = true, until = 9, time = 3)))), Store(file).load())
    }

    @Test
    fun `a snooze keeps its time when its card can't be read`() {
        val file = folder.root.resolve("inbox.json")
        file.writeText(
            """
            {"machines": [{"host": "enoki", "snoozes": [
              {"id": "t1:2:w3:turn", "agent": "t1", "blocked": false, "until": 5, "card": {"id": "t1:2:w3:turn"}, "time": 4},
              {"id": "t2:2:w3:turn"}
            ]}]}
            """,
        )
        assertEquals(listOf(Snooze("t1:2:w3:turn", "t1", blocked = false, until = 5, time = 4)), Store(file).load().machines.single().snoozes)
    }
}
