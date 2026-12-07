package io.github.amorfati.actovo.ui

import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Button
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import org.json.JSONObject

@Composable
internal fun RecallDraftPage(state: WorkbenchUiState, viewModel: WorkbenchViewModel, modifier: Modifier, onBack: () -> Unit) {
    val scope = rememberCoroutineScope()
    var drafts by remember { mutableStateOf(emptyList<JSONObject>()) }
    var current by remember { mutableStateOf(JSONObject()) }
    var path by remember { mutableStateOf("") }
    var title by remember { mutableStateOf("") }
    var body by remember { mutableStateOf("") }
    var message by remember { mutableStateOf("") }
    var problem by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    val editable = !busy && !state.fixture

    fun showDraft(draft: JSONObject) {
        current = draft
        val entry = draft.optJSONObject("entry")
        path = entry?.optString("path").orEmpty()
        title = entry?.optString("title").orEmpty()
        body = entry?.optString("content").orEmpty()
    }

    suspend fun reloadDrafts() {
        val values = viewModel.readInterconnect("/v1/recall/drafts").getJSONArray("drafts")
        drafts = (0 until values.length()).map(values::getJSONObject)
    }

    fun transact(operation: suspend () -> Unit) {
        if (busy || state.fixture) return
        busy = true
        problem = ""
        message = ""
        scope.launch {
            try {
                operation()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                problem = error.message ?: "草稿操作失败"
            } finally {
                busy = false
            }
        }
    }

    suspend fun resolve(action: String): JSONObject {
        val id = Uri.encode(current.getString("id"))
        return viewModel.writeInterconnect("/v1/recall/drafts/$id", JSONObject()
            .put("action", action)
            .put("expected_local_revision", current.getLong("local_revision")))
    }

    fun save(submit: Boolean) {
        transact {
            val entry = JSONObject(current.optJSONObject("entry")?.toString() ?: "{}")
                .put("path", path.trim()).put("title", title.trim()).put("content", body)
            val reply = viewModel.writeInterconnect("/v1/recall/drafts", JSONObject()
                .put("id", current.optString("id"))
                .put("expected_local_revision", current.optLong("local_revision"))
                .put("entry", entry))
            showDraft(reply.getJSONObject("draft"))
            message = "本机草稿已保存"
            if (submit) {
                val sent = resolve("submit").getJSONObject("draft")
                message = "已提交到 Recall，版本 ${sent.getLong("store_revision")}"
                showDraft(JSONObject())
            }
            reloadDrafts()
        }
    }

    BackHandler(onBack = onBack)
    LaunchedEffect(state.settings, state.fixture) { transact { reloadDrafts() } }
    LazyColumn(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item {
            TextButton(onClick = onBack) { Text("返回知识库") }
            Text("本机草稿", style = MaterialTheme.typography.titleLarge)
        }
        if (busy) item { LinearProgressIndicator(Modifier.fillMaxWidth()) }
        items(drafts, key = { it.getString("id") }) { draft ->
            val entry = draft.getJSONObject("entry")
            TextButton(enabled = editable, onClick = {
                transact {
                    val id = Uri.encode(draft.getString("id"))
                    showDraft(viewModel.readInterconnect("/v1/recall/drafts/$id").getJSONObject("draft"))
                }
            }) {
                Text(entry.optString("title").ifBlank { entry.getString("path") })
            }
        }
        item {
            TextButton(enabled = editable, onClick = { showDraft(JSONObject()); problem = ""; message = "" }) { Text("新建草稿") }
            OutlinedTextField(path, { path = it }, enabled = editable, singleLine = true,
                label = { Text("条目路径") }, modifier = Modifier.fillMaxWidth())
            OutlinedTextField(title, { title = it }, enabled = editable, singleLine = true,
                label = { Text("标题") }, modifier = Modifier.fillMaxWidth())
            OutlinedTextField(body, { body = it }, enabled = editable, minLines = 4, maxLines = 9,
                label = { Text("草稿正文") }, modifier = Modifier.fillMaxWidth())
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Button(enabled = editable && path.isNotBlank(), onClick = { save(false) }) { Text("保存") }
                TextButton(enabled = editable && path.isNotBlank(), onClick = { save(true) }) { Text("提交到 Recall") }
                if (current.optString("state") == "local_draft") {
                    TextButton(enabled = editable, onClick = {
                        transact { resolve("discard"); showDraft(JSONObject()); reloadDrafts() }
                    }) { Text("丢弃") }
                }
            }
        }
        if (message.isNotBlank()) item { Text(message) }
        if (problem.isNotBlank()) item { Text(problem, color = MaterialTheme.colorScheme.error) }
    }
}
