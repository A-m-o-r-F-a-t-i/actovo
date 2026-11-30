package io.github.amorfati.actovo.lifecycle

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import kotlinx.coroutines.CancellationException
import io.github.amorfati.actovo.WorkbenchApplication
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import org.json.JSONObject

class GuardianActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val result = goAsync()
        CoroutineScope(Dispatchers.IO).launch {
            try {
                val graph = (context.applicationContext as WorkbenchApplication).graph
                when (intent.action) {
                    ACTION_PAUSE -> graph.guardian.setPaused(true)
                    ACTION_RESUME -> graph.guardian.setPaused(false)
                    ACTION_STOP_CORE -> {
                        graph.termux.dispatch("stop", JSONObject().put("source", "notification"))
                    }
                }
            } catch (error: CancellationException) { throw error
            } catch (_: Exception) {
                Log.w("AgentDockGuardian", "Guardian action failed; retained operation state requires review")
            } finally {
                result.finish()
            }
        }
    }

    companion object {
        const val ACTION_PAUSE = "io.github.amorfati.actovo.guardian.PAUSE"
        const val ACTION_RESUME = "io.github.amorfati.actovo.guardian.RESUME"
        const val ACTION_STOP_CORE = "io.github.amorfati.actovo.guardian.STOP_CORE"
    }
}
