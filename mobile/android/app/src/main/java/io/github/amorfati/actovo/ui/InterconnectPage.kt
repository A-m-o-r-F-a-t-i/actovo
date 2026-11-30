package io.github.amorfati.actovo.ui

import android.net.Uri
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import org.json.JSONObject

private data class InterconnectItem(val id: String, val title: String, val description: String = "")

@Composable
internal fun InterconnectPage(state: WorkbenchUiState, viewModel: WorkbenchViewModel, modifier: Modifier) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    var device by rememberSaveable { mutableStateOf("") }
    var text by rememberSaveable { mutableStateOf("") }
    var query by rememberSaveable { mutableStateOf("") }
    var selection by rememberSaveable { mutableStateOf("") }
    var generation by remember { mutableIntStateOf(0) }
    var peers by remember { mutableStateOf(emptyList<InterconnectItem>()) }
    var results by remember { mutableStateOf(emptyList<InterconnectItem>()) }
    var connection by remember { mutableStateOf("") }
    var body by remember { mutableStateOf("") }
    var problem by remember { mutableStateOf("") }
    var reading by remember { mutableStateOf(false) }

    LaunchedEffect(state.settings.endpoint, tab, device, query, selection, generation, state.fixture) {
        if (state.fixture) return@LaunchedEffect
        reading = true
        problem = ""
        body = ""
        try {
            val list = viewModel.readInterconnect("/v1/peers")
            peers = objects(list, "peers").map { InterconnectItem(it.optString("id"), it.optString("display_name").ifBlank { it.optString("id") }) }
            if (device.isNotEmpty() && peers.none { it.id == device }) {
                device = ""
                return@LaunchedEffect
            }
            when (tab) {
                0 -> {
                    connection = if (list.optBoolean("enabled")) {
                        if (peers.isEmpty()) "尚未配置远程设备" else "选择设备以读取任务"
                    } else "设备互联已关闭"
                    results = if (device.isEmpty()) emptyList() else objects(
                        viewModel.readInterconnect("/v1/peers/${Uri.encode(device)}/tasks?query=${Uri.encode(query)}"), "tasks"
                    ).map { InterconnectItem(it.optString("conversation_id"), it.optString("title"), it.optString("status")) }
                    if (device.isNotEmpty() && selection.isNotEmpty()) {
                        val path = "/v1/peers/${Uri.encode(device)}/conversations/${Uri.encode(selection)}"
                        val conversation = viewModel.readInterconnect(path)
                        val calls = objects(viewModel.readInterconnect("$path/calls"), "calls")
                        body = (listOf(conversation.optString("title")) + calls.map {
                            it.optString("tool") + " · " + it.optString("status")
                        }).joinToString("\n")
                    }
                }
                1 -> {
                    results = emptyList()
                    connection = if (device.isEmpty()) "请选择设备" else {
                        val info = viewModel.readInterconnect("/v1/peers/${Uri.encode(device)}/summary")
                        "${info.optString("display_name")} · ${info.optString("platform")} · ACTOVO ${info.optString("core_version")}"
                    }
                }
                2 -> {
                    val authority = viewModel.readInterconnect("/v1/recall/authority")
                    connection = if (authority.optString("connection") == "disabled") "Recall 已关闭"
                        else "${authority.optString("authority_device_name")} · 版本 ${authority.optLong("store_revision")}"
                    results = objects(viewModel.readInterconnect("/v1/recall/search?query=${Uri.encode(query)}"), "entries").map {
                        InterconnectItem(it.optString("path"), it.optString("title"), it.optString("scope"))
                    }
                    if (selection.isNotEmpty()) {
                        body = viewModel.readInterconnect("/v1/recall/entry?path=${Uri.encode(selection)}").optJSONObject("entry")?.optString("content").orEmpty()
                    }
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            problem = error.message ?: "读取设备或 Recall 失败"
        } finally {
            reading = false
        }
    }

    LazyColumn(modifier, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item {
            if (state.fixture) Text("设备互联与 Recall")
            TabRow(selectedTabIndex = tab) {
                listOf("任务", "连接", "Recall").forEachIndexed { index, label ->
                    Tab(selected = tab == index, onClick = { tab = index; selection = ""; text = ""; query = ""; results = emptyList() },
                        text = { Text(label) })
                }
            }
        }
        if (tab != 2) items(peers) { peer ->
            FilterChip(selected = device == peer.id, onClick = { device = peer.id; selection = ""; results = emptyList() }, label = { Text(peer.title) })
        }
        item {
            if (reading) LinearProgressIndicator(Modifier.fillMaxWidth())
            if (problem.isNotBlank()) Text(problem, color = MaterialTheme.colorScheme.error)
            if (connection.isNotBlank()) Text(connection, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (tab != 1) item {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(text, { text = it }, label = { Text(if (tab == 2) "搜索 Recall" else "搜索任务") },
                    singleLine = true, modifier = Modifier.weight(1f))
                Button(onClick = { query = text.trim(); selection = ""; generation++ }, enabled = !reading, modifier = Modifier.testTag("interconnect-search")) { Text("搜索") }
            }
        }
        items(results) { row ->
            OutlinedButton(onClick = { selection = row.id }, enabled = row.id.isNotEmpty(), modifier = Modifier.fillMaxWidth()) {
                Text(listOf(row.title, row.description).filter { it.isNotBlank() }.joinToString(" · "))
            }
        }
        if (body.isNotBlank()) item { Text(body, modifier = Modifier.testTag("interconnect-detail")) }
        item { TextButton(onClick = { generation++ }, enabled = !reading) { Text("重新读取") } }
    }
}

private fun objects(data: JSONObject, key: String): List<JSONObject> {
    val group = data.optJSONArray(key) ?: return emptyList()
    return (0 until group.length()).mapNotNull(group::optJSONObject)
}
