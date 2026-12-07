package io.github.amorfati.actovo

import android.app.Application
import androidx.work.Configuration
import io.github.amorfati.actovo.data.CredentialStore
import io.github.amorfati.actovo.data.SafProjectStore
import io.github.amorfati.actovo.data.RemoteOAuthPairingManager
import io.github.amorfati.actovo.data.SettingsStore
import io.github.amorfati.actovo.data.WorkbenchRepository
import io.github.amorfati.actovo.data.PrivateCacheCleaner
import io.github.amorfati.actovo.termux.PendingOperationStore
import io.github.amorfati.actovo.termux.LocalCorePairingManager
import io.github.amorfati.actovo.termux.TermuxCommandDispatcher
import io.github.amorfati.actovo.lifecycle.GuardianController
import io.github.amorfati.actovo.lifecycle.AndroidGuardianEffects

class WorkbenchApplication : Application(), Configuration.Provider {
    // WorkManager.getInstance(context) initializes only when a scheduler needs
    // it; provider acquisition alone must not open the guardian's database.
    override val workManagerConfiguration: Configuration
        get() = Configuration.Builder().build()

    lateinit var graph: AppGraph
        private set

    override fun onCreate() {
        super.onCreate()
        graph = AppGraph(this)
    }
}

class AppGraph(application: Application) {
    init { PrivateCacheCleaner.cleanup(application.cacheDir) }

    val settings = SettingsStore(application)
    val credentials = CredentialStore(application)
    val phoneExecutor = io.github.amorfati.actovo.execution.PhoneExecutor(application, credentials)
    val operations = PendingOperationStore(application)
    val localPairing = LocalCorePairingManager(application, credentials).also {
        it.cleanupExpired(System.currentTimeMillis())
    }
    val remoteOAuth = RemoteOAuthPairingManager(credentials)
    val projects = SafProjectStore(application)
    val repository = WorkbenchRepository(application, settings, credentials)
    val termux = TermuxCommandDispatcher(application, operations, localPairing, settings)
    val guardian = GuardianController(settings::current, settings::update, AndroidGuardianEffects(application))
}
