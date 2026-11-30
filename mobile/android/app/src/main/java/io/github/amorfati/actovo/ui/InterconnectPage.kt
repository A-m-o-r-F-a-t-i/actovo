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
import io.github.amorfati.actovo.model.WorkbenchItem
import kotlinx.coroutines.CancellationException
import org.json.JSONObject

private data class InterconnectItem(val id: String, val title: String, val description: String = "", val source: String = "", val deviceId: String = "")

@Composable
internal fun InterconnectPage(state: WorkbenchUiState, viewModel: WorkbenchViewModel, modifier: Modifier) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    var device by rememberSaveable { mutableStateOf("") }
    var text by rememberSaveable { mutableStateOf("") }
    var query by rememberSaveable { mutableStateOf("") }
    var selection by rememberSaveable { mutableStateOf("") }
    var selectedSource by rememberSaveable { mutableStateOf("") }
    var selectedIdentity by rememberSaveable { mutableStateOf("") }
    var recallIsLocal by remember { mutableStateOf(false) }
    var generation by remember { mutableIntStateOf(0) }
    var peers by remember { mutableStateOf(emptyList<InterconnectItem>()) }
    var results by remember { mutableStateOf(emptyList<InterconnectItem>()) }
    var connection by remember { mutableStateOf("") }
    var body by remember { mutableStateOf("") }
    var problem by remember { mutableStateOf("") }
    var reading by remember { mutableStateOf(false) }

    LaunchedEffect(state.settings.endpoint, tab, device, query, selection, selectedSource, selectedIdentity, generation, state.fixture) {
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
                    val path = if (device.isEmpty()) "/v1/peer-tasks" else "/v1/peers/${Uri.encode(device)}/tasks"
                    val page = viewModel.readInterconnect("$path?query=${Uri.encode(query)}")
                    results = taskItems(page, device)
                    if (device.isEmpty()) connection = sourceProgress(page)
                    if (selection.isNotEmpty()) {
                        body = readPeerConversation(viewModel, selectedSource, selection)
                    }
                }
                1 -> {
                    results = emptyList()
                    connection = if (device.isEmpty()) "请选择设备" else {
                        val info = viewModel.readInterconnect("/v1/peers/${Uri.encode(device)}/summary")
                        "${info.optString("display_name")} · ${info.optString("platform")} · ACTOVO ${info.optString("core_version")}"
                    }
                }
                3 -> {
                    val response = viewModel.readInterconnect("/v1/recall/tasks?query=${Uri.encode(query)}")
                    recallIsLocal = response.optString("connection") == "host"
                    val page = response.optJSONObject("task_directory")
                    results = if (page == null) emptyList() else taskItems(page, "")
                    connection = if (page == null) "Recall 已关闭" else sourceProgress(page)
                    if (selection.isNotEmpty()) {
                        val connected = selectedSource != "self" && peers.any { it.id == selectedSource } && selectedIdentity.isNotEmpty() &&
                            viewModel.readInterconnect("/v1/peers/${Uri.encode(selectedSource)}/summary").optString("device_id") == selectedIdentity
                        body = if (connected) readPeerConversation(viewModel, selectedSource, selection) else "请连接任务所属设备"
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
            PrimaryTabRow(selectedTabIndex = tab) {
                listOf("任务", "连接", "知识", "Recall 任务").forEachIndexed { index, label ->
                    Tab(selected = tab == index, onClick = { tab = index; selection = ""; text = ""; query = ""; results = emptyList() },
                        text = { Text(label) })
                }
            }
        }
        if (tab == 0) item {
            FilterChip(selected = device.isEmpty(), onClick = { device = ""; selection = ""; results = emptyList() }, label = { Text("所有设备") })
        }
        if (tab < 2) items(peers) { peer ->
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
            OutlinedButton(onClick = {
                if (tab != 2 && (row.source.isEmpty() || tab == 3 && row.source == "self" && recallIsLocal)) {
                    viewModel.selectConversation(WorkbenchItem(row.id, row.title))
                } else {
                    selectedSource = row.source
                    selectedIdentity = row.deviceId
                    selection = row.id
                }
            }, enabled = row.id.isNotEmpty(), modifier = Modifier.fillMaxWidth()) {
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

private fun sourceProgress(page: JSONObject): String {
    val sources = objects(page, "coverage")
    val complete = sources.count { it.optString("state") == "completed" }
    return "$complete/${sources.size} 台设备已读完"
}

private fun taskItems(data: JSONObject, device: String): List<InterconnectItem> =
    objects(data, "tasks").map {
        val source = it.optString("source_id", device)
        val name = if (source.isEmpty()) "本机" else it.optString("source_name")
        val freshness = if (it.optString("freshness") == "cached") "离线缓存" else ""
        InterconnectItem(it.optString("conversation_id"), it.optString("title"),
            listOf(it.optString("status"), name, freshness).filter(String::isNotBlank).joinToString(" · "), source, it.optString("device_id"))
    }

private suspend fun readPeerConversation(viewModel: WorkbenchViewModel, device: String, id: String): String {
    val path = "/v1/peers/${Uri.encode(device)}/conversations/${Uri.encode(id)}"
    val conversation = viewModel.readInterconnect(path)
    val calls = objects(viewModel.readInterconnect("$path/calls"), "calls")
    return (listOf(conversation.optString("title")) + calls.map {
        it.optString("tool") + " · " + it.optString("status")
    }).joinToString("\n")
}
