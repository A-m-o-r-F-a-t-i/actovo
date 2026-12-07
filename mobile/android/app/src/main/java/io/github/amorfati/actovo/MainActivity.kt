package io.github.amorfati.actovo

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.compose.runtime.getValue
import io.github.amorfati.actovo.ui.WorkbenchApp
import io.github.amorfati.actovo.ui.WorkbenchTheme
import io.github.amorfati.actovo.ui.WorkbenchViewModel

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val fixture = intent.getBooleanExtra(EXTRA_FIXTURE, false)
        val viewModel = ViewModelProvider(this, WorkbenchViewModel.Factory(application, fixture))[WorkbenchViewModel::class.java]
        setContent {
            val state by viewModel.state.collectAsStateWithLifecycle()
            WorkbenchTheme(state.settings.theme) {
                WorkbenchApp(state = state, viewModel = viewModel)
            }
        }
    }

    companion object {
        const val EXTRA_FIXTURE = "io.github.amorfati.actovo.extra.FIXTURE"
    }
}
