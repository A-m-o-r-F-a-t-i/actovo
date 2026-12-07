package io.github.amorfati.actovo.ui

import android.net.Uri
import androidx.compose.runtime.mutableStateMapOf
import io.github.amorfati.actovo.data.CoreRequestException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.util.UUID

internal data class PeerInsertionScope(val device: String, val identity: String, val conversation: String, val task: String)
internal data class PeerInsertionTarget(val scope: PeerInsertionScope, val thread: String)

internal class PeerInsertionController(
    private val scope: CoroutineScope,
    private val read: suspend (String) -> JSONObject,
    private val write: suspend (String, JSONObject) -> JSONObject
) {
    private data class PeerDraft(val submission: String, val text: String)

    private val peerDrafts = mutableStateMapOf<PeerInsertionTarget, PeerDraft>()
    private val peerReceipts = mutableStateMapOf<PeerInsertionTarget, String>()
    private val peerSending = mutableStateMapOf<PeerInsertionTarget, Boolean>()
    private val peerSubmissions = mutableStateMapOf<PeerInsertionTarget, PeerDraft>()
    private val lastPeerSubmissions = mutableStateMapOf<PeerInsertionScope, PeerInsertionTarget>()

    fun draftText(target: PeerInsertionTarget) = peerDrafts[target]?.text.orEmpty()

    fun updateDraft(target: PeerInsertionTarget, text: String) {
        if (text.isEmpty()) peerDrafts.remove(target)
        else if (peerDrafts[target]?.text != text) peerDrafts[target] = PeerDraft(UUID.randomUUID().toString(), text)
    }

    fun hasSubmission(target: PeerInsertionTarget) = peerSubmissions.containsKey(target)
    fun lastSubmission(scope: PeerInsertionScope) = lastPeerSubmissions[scope]

    fun send(target: PeerInsertionTarget) {
        val draft = peerDrafts[target] ?: return
        if (draft.text.isBlank() || draft.text.toByteArray(Charsets.UTF_8).size > 8192 || peerSending[target] == true) return
        peerSubmissions[target] = draft
        lastPeerSubmissions[target.scope] = target
        peerSending[target] = true
        peerReceipts[target] = "正在发送"
        scope.launch {
            try {
                val response = write(peerInsertionPath(target), JSONObject()
                    .put("submission_id", draft.submission).put("text", draft.text)
                    .put("conversation_id", target.scope.conversation).put("thread_id", target.thread)
                    .apply { if (target.scope.identity.isNotEmpty()) put("target_device_id", target.scope.identity) })
                applyPeerReceipt(target, draft, response)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: CoreRequestException) {
                peerReceipts[target] = when (error.errorCode) {
                    "PEER_ACCESS_DENIED" -> "没有插入权限"
                    "PEER_TARGET_NOT_FOUND", "PEER_TARGET_CHANGED" -> "目标任务已变化"
                    else -> "发送结果未知"
                }
            } catch (_: Exception) {
                peerReceipts[target] = "发送结果未知"
            } finally {
                peerSending.remove(target)
            }
        }
    }

    fun checkReceipt(target: PeerInsertionTarget) {
        val draft = peerSubmissions[target] ?: return
        if (peerSending[target] == true) return
        peerSending[target] = true
        scope.launch {
            try {
                val query = "?conversation_id=${Uri.encode(target.scope.conversation)}&submission_id=${Uri.encode(draft.submission)}" +
                    "&target_device_id=${Uri.encode(target.scope.identity)}"
                applyPeerReceipt(target, draft, read(peerInsertionPath(target) + query))
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                peerReceipts[target] = "暂时无法查询状态"
            } finally {
                peerSending.remove(target)
            }
        }
    }

    private fun peerInsertionPath(target: PeerInsertionTarget) =
        "/v1/peers/${Uri.encode(target.scope.device)}/tasks/${Uri.encode(target.scope.task)}/insertions"

    private fun applyPeerReceipt(target: PeerInsertionTarget, draft: PeerDraft, response: JSONObject) {
        if (response.optString("insertion_id").isNotEmpty() && peerDrafts[target] == draft) peerDrafts.remove(target)
        peerReceipts[target] = when (response.optString("status")) {
            "queued", "pending", "reserved" -> "已排队"
            "inner_appended" -> "已附送，等待接收回执"
            "outer_forwarded", "delivered" -> "已送达"
            "acknowledged" -> "已确认接收"
            "expired" -> "已过期"
            "cancelled" -> "已撤回"
            "target_changed" -> "目标已变化"
            "delivery_unknown" -> "送达结果未知"
            "not_found" -> "未找到发送记录"
            else -> "发送结果未知"
        }
    }

    fun isBusy(target: PeerInsertionTarget) = peerSending[target] == true

    fun receipt(target: PeerInsertionTarget) = peerReceipts[target]
}
