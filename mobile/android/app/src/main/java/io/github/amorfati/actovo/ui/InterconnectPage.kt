package io.github.amorfati.actovo.ui

import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.github.amorfati.actovo.model.WorkbenchItem
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import org.json.JSONObject

private data class InterconnectItem(val id: String, val title: String, val description: String = "", val source: String = "", val deviceId: String = "", val taskId: String = "")

internal data class PeerInsertionScope(val device: String, val identity: String, val conversation: String, val task: String)
internal data class PeerInsertionTarget(val scope: PeerInsertionScope, val thread: String)

private data class PeerConversationView(
    val title: String, val context: String, val plan: List<String>, val calls: List<String>, val insertionTarget: PeerInsertionTarget?,
    val receiptScope: PeerInsertionScope?
)

@Composable
internal fun InterconnectPage(state: WorkbenchUiState, viewModel: WorkbenchViewModel, modifier: Modifier) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    var device by rememberSaveable { mutableStateOf("") }
    var text by rememberSaveable { mutableStateOf("") }
    var query by rememberSaveable { mutableStateOf("") }
    var viewingDrafts by rememberSaveable { mutableStateOf(false) }
    var selection by remember(state.settings, tab, device, query) { mutableStateOf<InterconnectItem?>(null) }
    var recallIsLocal by remember { mutableStateOf(false) }
    var generation by remember { mutableIntStateOf(0) }
    var peers by remember(state.settings) { mutableStateOf(emptyList<InterconnectItem>()) }
    var loadedPeers by remember(state.settings) { mutableIntStateOf(-1) }
    val listState = rememberLazyListState()
    var results by remember(state.settings, tab, device, query, generation) { mutableStateOf(emptyList<InterconnectItem>()) }
    var requestedPage by remember(state.settings, tab, device, query, generation) { mutableIntStateOf(0) }
    var nextCursor by remember(state.settings, tab, device, query, generation) { mutableStateOf("") }
    var snapshot by remember(state.settings, tab, device, query, generation) { mutableStateOf("") }
    var connection by remember { mutableStateOf("") }
    var problem by remember { mutableStateOf("") }
    var reading by remember { mutableStateOf(false) }
    var body by remember(selection, generation) { mutableStateOf("") }
    var peerConversation by remember(selection, generation) { mutableStateOf<PeerConversationView?>(null) }
    var detailProblem by remember(selection, generation) { mutableStateOf("") }
    var captureWritable by remember(selection, generation) { mutableStateOf(false) }
    var reviewing by remember { mutableStateOf(false) }
    val reviewScope = rememberCoroutineScope()

    LaunchedEffect(state.settings, tab, device, query, generation, requestedPage, state.fixture, viewingDrafts) {
        if (state.fixture || viewingDrafts) return@LaunchedEffect
        reading = true
        problem = ""
        try {
            if (loadedPeers != generation) {
                val list = viewModel.readInterconnect("/v1/peers")
                peers = listOf(InterconnectItem("self", "本机")) + objects(list, "peers").map {
                    InterconnectItem(it.optString("id"), it.optString("display_name").ifBlank { "远程设备" })
                }
                loadedPeers = generation
                if (device.isNotEmpty() && peers.none { it.id == device }) {
                    device = ""
                    return@LaunchedEffect
                }
                connection = if (list.optBoolean("enabled")) {
                    if (peers.size == 1) "尚未配置远程设备" else ""
                } else "设备互联已关闭"
            }
            when (tab) {
                0 -> {
                    val filter = "query=${Uri.encode(query)}"
                    val cursor = "cursor=${Uri.encode(nextCursor)}"
                    val directory = device.isEmpty() || device == "self"
                    val path = if (directory) "/v1/peer-tasks" else "/v1/peers/${Uri.encode(device)}/tasks"
                    val params = when {
                        requestedPage == 0 && device == "self" -> "$filter&source=self"
                        requestedPage == 0 -> filter
                        directory -> cursor
                        else -> "$filter&snapshot=${Uri.encode(snapshot)}&$cursor"
                    }
                    val page = viewModel.readInterconnect("$path?limit=50&$params")
                    results = results + taskItems(page, device, peers.firstOrNull { it.id == device }?.title.orEmpty())
                    nextCursor = page.optString("next_cursor")
                    snapshot = page.optString("snapshot")
                    if (directory) connection = sourceProgress(page)
                }
                1 -> {
                    results = emptyList()
                    connection = if (device == "self") "本机" else if (device.isEmpty()) "请选择设备" else {
                        val info = viewModel.readInterconnect("/v1/peers/${Uri.encode(device)}/summary")
                        "${info.optString("display_name")} · ${info.optString("platform")} · ACTOVO ${info.optString("core_version")}"
                    }
                }
                3 -> {
                    val params = if (requestedPage == 0) "query=${Uri.encode(query)}" else "cursor=${Uri.encode(nextCursor)}"
                    val response = viewModel.readInterconnect("/v1/recall/tasks?limit=50&$params")
                    recallIsLocal = response.optString("connection") == "host"
                    val page = response.optJSONObject("task_directory")
                    if (page != null) results = results + taskItems(page, "")
                    nextCursor = page?.optString("next_cursor").orEmpty()
                    connection = if (page == null) "Recall 已关闭" else sourceProgress(page)
                }
                4 -> {
                    val inbox = viewModel.readInterconnect("/v1/recall/inbox")
                    connection = when {
                        inbox.optString("connection") == "disabled" -> "Recall 已关闭"
                        inbox.optBoolean("frozen") -> "只读归档"
                        else -> ""
                    }
                    results = objects(inbox, "inbox").map {
                        val draft = it.getJSONObject("draft")
                        InterconnectItem(it.optString("id"), draft.optString("title").ifBlank { draft.optString("path") })
                    }
                }
                2 -> {
                    val authority = viewModel.readInterconnect("/v1/recall/search?query=${Uri.encode(query)}")
                    connection = if (authority.optString("connection") == "disabled") "Recall 已关闭"
                        else "${authority.optString("authority_device_name")} · 版本 ${authority.optLong("store_revision")}"
                    if (authority.optBoolean("frozen")) connection += " · 只读归档"
                    if (authority.optString("connection") == "offline_copy") connection += " · 离线副本"
                    results = objects(authority, "entries").map {
                        InterconnectItem(it.optString("path"), it.optString("title"), it.optString("scope"))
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

    LaunchedEffect(state.settings, tab, selection, generation, state.fixture) {
        val row = selection ?: return@LaunchedEffect
        if (state.fixture) return@LaunchedEffect
        try {
            body = when (tab) {
                2 -> {
                    val value = viewModel.readInterconnect("/v1/recall/entry?path=${Uri.encode(row.id)}")
                    val entry = value.optJSONObject("entry")
                    if (entry != null && value.optString("connection") == "offline_copy") {
                        "离线副本 · 版本 ${entry.optLong("revision")}\n${entry.optString("title", row.id)}"
                    } else entry?.optString("content").orEmpty()
                }
                3 -> {
                    val connected = row.source != "self" && peers.any { it.id == row.source } && row.deviceId.isNotEmpty() &&
                        viewModel.readInterconnect("/v1/peers/${Uri.encode(row.source)}/summary").optString("device_id") == row.deviceId
                    if (connected) peerConversation = readPeerConversation(viewModel, row)
                    else detailProblem = "请连接任务所属设备"
                    ""
                }
                4 -> {
                    val capture = viewModel.readInterconnect("/v1/recall/inbox/${Uri.encode(row.id)}")
                    val draft = capture.optJSONObject("capture")?.optJSONObject("draft")
                    captureWritable = draft != null && !capture.optBoolean("frozen")
                    draft?.let { "${it.optString("path")}\n\n${it.optString("content")}" }.orEmpty()
                }
                else -> {
                    peerConversation = readPeerConversation(viewModel, row)
                    ""
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            detailProblem = error.message ?: "读取任务详情失败"
        }
    }

    val selectedTask = selection
    if ((tab == 0 || tab == 3) && selectedTask != null) {
        RemoteConversationPage(selectedTask.title, peerConversation, detailProblem, viewModel, modifier) { selection = null }
        return
    }
    if (tab == 2 && viewingDrafts) {
        RecallDraftPage(state, viewModel, modifier) { viewingDrafts = false }
        return
    }

    LazyColumn(modifier, state = listState, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item {
            if (state.fixture) Text("设备互联与 Recall")
            PrimaryScrollableTabRow(selectedTabIndex = tab, edgePadding = 0.dp) {
                listOf("任务", "连接", "知识", "Recall 任务", "待审收件箱").forEachIndexed { index, label ->
                    Tab(selected = tab == index, onClick = { if (tab != index) { tab = index; text = ""; query = "" } },
                        text = { Text(label) })
                }
            }
        }
        if (tab == 0) item {
            FilterChip(selected = device.isEmpty(), onClick = { device = "" }, label = { Text("所有设备") })
        }
        if (tab < 2) items(peers) { peer ->
            FilterChip(selected = device == peer.id, onClick = { device = peer.id }, label = { Text(peer.title) })
        }
        item {
            if (reading) LinearProgressIndicator(Modifier.fillMaxWidth())
            if (problem.isNotBlank()) Text(problem, color = MaterialTheme.colorScheme.error)
            if (connection.isNotBlank()) Text(connection, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (tab == 0 || tab == 2 || tab == 3) item {
            if (tab == 2) TextButton(onClick = { viewingDrafts = true }) { Text("本机草稿") }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(text, { text = it }, label = { Text(if (tab == 2) "搜索 Recall" else "搜索任务") },
                    singleLine = true, modifier = Modifier.weight(1f))
                Button(onClick = { query = text.trim(); selection = null; generation++ }, enabled = !reading, modifier = Modifier.testTag("interconnect-search")) { Text("搜索") }
            }
        }
        items(results) { row ->
            OutlinedButton(onClick = {
                if ((tab == 0 || tab == 3) && (row.source.isEmpty() || row.source == "self" && (tab == 0 || recallIsLocal))) {
                    viewModel.selectConversation(WorkbenchItem(row.id, row.title))
                } else {
                    selection = row
                }
            }, enabled = row.id.isNotEmpty(), modifier = Modifier.fillMaxWidth()) {
                Text(listOf(row.title, row.description).filter { it.isNotBlank() }.joinToString(" · "))
            }
        }
        if (nextCursor.isNotEmpty()) item {
            TextButton(onClick = { requestedPage++ }, enabled = !reading) { Text("加载更多") }
        }
        if (detailProblem.isNotBlank()) item { Text(detailProblem, color = MaterialTheme.colorScheme.error) }
        if (body.isNotBlank()) item { Text(body, modifier = Modifier.testTag("interconnect-detail")) }
        val capture = selection
        if (tab == 4 && captureWritable && capture != null) item {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("accept" to "接受", "discard" to "丢弃").forEach { (action, label) ->
                    OutlinedButton(onClick = {
                        reviewing = true
                        reviewScope.launch {
                            try {
                                viewModel.reviewRecallCapture(capture.id, action)
                                if (selection == capture) selection = null
                                generation++
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (error: Exception) {
                                if (selection == capture) detailProblem = error.message ?: "审核失败"
                            } finally {
                                reviewing = false
                            }
                        }
                    }, enabled = !reviewing) { Text(label) }
                }
            }
        }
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

private fun taskItems(data: JSONObject, device: String, deviceName: String = ""): List<InterconnectItem> =
    objects(data, "tasks").map {
        val source = it.optString("source_id", device)
        val name = if (source.isEmpty() || source == "self" && device == "self") "本机" else it.optString("source_name", deviceName)
        val freshness = if (it.optString("freshness") == "cached") "离线缓存" else ""
        val progress = it.optInt("plan_total").takeIf { total -> total > 0 }?.let { total -> "${it.optInt("plan_completed")}/$total" }.orEmpty()
        val status = when (it.optString("status")) {
            "active" -> "运行中"
            "blocked" -> "已暂停"
            "completed" -> "已完成"
            else -> ""
        }
        InterconnectItem(it.optString("conversation_id"), it.optString("title"),
            listOf(it.optString("project"), status, name, progress, freshness).filter(String::isNotBlank).joinToString(" · "),
            source, it.optString("device_id"), it.optString("task_id"))
    }

private suspend fun readPeerConversation(viewModel: WorkbenchViewModel, row: InterconnectItem): PeerConversationView {
    val path = "/v1/peers/${Uri.encode(row.source)}/conversations/${Uri.encode(row.id)}"
    val conversation = viewModel.readInterconnect(path)
    val identity = conversation.optString("device_id")
    check(row.deviceId.isEmpty() || identity.isEmpty() || row.deviceId == identity) { "任务所属设备已变化，请刷新任务列表" }
    val timeline = viewModel.readInterconnect("$path/calls")
    val calls = objects(timeline, "calls").map {
        val elapsed = it.optLong("elapsed_ms", -1).takeIf { value -> value >= 0 }?.let { value -> "$value ms" }.orEmpty()
        it.optString("started_at", it.optString("updated_at")) to listOf(it.optString("tool"), it.optString("server"), it.optString("tool_route"), it.optString("status"), elapsed)
            .filter(String::isNotBlank).joinToString(" · ")
    }
    val insertions = objects(timeline, "insertions").map {
        it.optString("created_at") to "用户补充 · ${it.optString("status")}\n${it.optString("text")}"
    }
    val selectedTask = conversation.optString("summary_task_id") == row.taskId
    val context = listOf(conversation.optString("workspace_name"), conversation.optString("task_status").takeIf { selectedTask }.orEmpty())
        .filter(String::isNotBlank).joinToString(" · ")
    val plan = if (selectedTask) objects(conversation, "plan").map { it.optString("status") + " · " + it.optString("title") } else emptyList()
    val scope = PeerInsertionScope(row.source, identity, row.id, row.taskId)
    val thread = conversation.optString("thread_id")
    val target = if (conversation.optBoolean("can_insert") && conversation.optString("task_id") == row.taskId && thread.isNotEmpty()) {
        PeerInsertionTarget(scope, thread)
    } else null
    val receiptScope = scope.takeIf { conversation.optBoolean("can_check_insertion") }
    val messages = (calls + insertions).sortedByDescending { it.first }.map { it.second }
    return PeerConversationView(conversation.optString("title", row.title), context, plan, messages, target, receiptScope)
}

@Composable
private fun RemoteConversationPage(
    title: String, conversation: PeerConversationView?, error: String,
    viewModel: WorkbenchViewModel, modifier: Modifier, onBack: () -> Unit
) {
    BackHandler(onBack = onBack)
    Column(modifier, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        TextButton(onClick = onBack) { Text("返回任务") }
        Text(conversation?.title ?: title, style = MaterialTheme.typography.titleLarge)
        if (error.isNotBlank()) Text(error, color = MaterialTheme.colorScheme.error)
        if (conversation == null && error.isBlank()) LinearProgressIndicator(Modifier.fillMaxWidth())
        if (conversation != null) {
            if (conversation.context.isNotBlank()) Text(conversation.context, style = MaterialTheme.typography.bodySmall)
            LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                items(conversation.plan) { step -> Text(step) }
                items(conversation.calls) { call -> Text(call, modifier = Modifier.testTag("interconnect-detail")) }
            }
            val activeTarget = conversation.insertionTarget
            val target = activeTarget ?: conversation.receiptScope?.let(viewModel::lastPeerSubmission)
            if (target != null) {
                val draft = viewModel.peerDraftText(target)
                if (activeTarget != null) {
                    InsertionTextField(draft) {
                        if (it.toByteArray(Charsets.UTF_8).size <= 8192) viewModel.updatePeerDraft(target, it)
                    }
                }
                val busy = viewModel.peerSending[target] == true
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (activeTarget != null) {
                        Button(onClick = { viewModel.sendPeerInsertion(target) },
                            enabled = draft.isNotBlank() && !busy) { Text("发送插入") }
                    }
                    if (viewModel.hasPeerSubmission(target)) {
                        TextButton(onClick = { viewModel.checkPeerInsertion(target) }, enabled = !busy) { Text("查询状态") }
                    }
                }
                viewModel.peerReceipts[target]?.let { Text(it) }
            }
        }
    }
}
