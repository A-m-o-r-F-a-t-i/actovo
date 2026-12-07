package io.github.amorfati.actovo.ui

import android.net.Uri
import io.github.amorfati.actovo.data.ManagementContract
import io.github.amorfati.actovo.data.SafEntry
import io.github.amorfati.actovo.data.SafProjectStore
import io.github.amorfati.actovo.data.SettingsStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

data class ProjectFilesState(
    val projectRoots: List<SafEntry> = emptyList(),
    val projectFiles: List<SafEntry> = emptyList(),
    val selectedProjectName: String = "",
    val projectPreview: String = "",
    val projectMessage: String = "",
    val projectBusy: Boolean = false
)

class ProjectFilesController(
    private val scope: CoroutineScope,
    private val settingsStore: SettingsStore,
    private val projectStore: SafProjectStore,
    private val fixture: () -> Boolean,
    private val fixtureBlocked: () -> Unit
) {
    private val _state = MutableStateFlow(ProjectFilesState())
    val state = _state.asStateFlow()

    fun refreshProjectRoots() {
        if (fixture()) {
            _state.update { it.copy(
                projectRoots = listOf(SafEntry("Android Demo", "Android Demo", "fixture://project", true, -1, "vnd.android.document/directory")),
                projectMessage = "Fixture 工程目录；不读取真实 SAF。"
            ) }
            return
        }
        if (_state.value.projectBusy) return
        scope.launch {
            _state.update { it.copy(projectBusy = true, projectMessage = "正在读取项目目录…") }
            try {
                val settings = settingsStore.current()
                val projects = withContext(Dispatchers.IO) { projectStore.listProjects(settings.projectTreeUri) }
                val projectNames = projects.mapTo(mutableSetOf(), SafEntry::name)
                _state.update { it.copy(
                    projectBusy = false,
                    projectRoots = projects,
                    projectFiles = if (it.selectedProjectName in projectNames) it.projectFiles else emptyList(),
                    selectedProjectName = it.selectedProjectName.takeIf { selected -> selected in projectNames }.orEmpty(),
                    projectPreview = "",
                    projectMessage = "读取到 ${projects.size} 个工程目录。"
                ) }
            } catch (error: CancellationException) { throw error
            } catch (error: Exception) {
                _state.update { it.copy(projectBusy = false, projectMessage = ManagementContract.failure(error)) }
            }
        }
    }

    fun selectProject(name: String) {
        if (fixture()) {
            _state.update { it.copy(
                selectedProjectName = name,
                projectFiles = listOf(
                    SafEntry("README.md", "README.md", "fixture://readme", false, 128, "text/markdown"),
                    SafEntry("src", "src", "fixture://src", true, -1, "vnd.android.document/directory"),
                    SafEntry("main.c", "src/main.c", "fixture://main", false, 256, "text/x-csrc")
                ),
                projectPreview = "",
                projectMessage = "Fixture 文件树；不读取真实 SAF。"
            ) }
            return
        }
        if (_state.value.projectBusy) return
        scope.launch {
            _state.update { it.copy(projectBusy = true, selectedProjectName = name, projectPreview = "", projectMessage = "正在读取工程…") }
            try {
                val settings = settingsStore.current()
                val files = withContext(Dispatchers.IO) { projectStore.listProject(settings.projectTreeUri, name) }
                _state.update { it.copy(projectBusy = false, projectFiles = files, projectMessage = "工程包含 ${files.size} 个有界展示项。") }
            } catch (error: CancellationException) { throw error
            } catch (error: Exception) {
                _state.update { it.copy(projectBusy = false, projectFiles = emptyList(), projectMessage = ManagementContract.failure(error)) }
            }
        }
    }

    fun previewProjectFile(relativePath: String) {
        if (fixture()) {
            _state.update { it.copy(projectPreview = "# Fixture preview\n\n$relativePath\nNo real file was read.") }
            return
        }
        val project = _state.value.selectedProjectName
        if (project.isBlank() || _state.value.projectBusy) return
        scope.launch {
            _state.update { it.copy(projectBusy = true, projectPreview = "", projectMessage = "正在读取文本预览…") }
            try {
                val settings = settingsStore.current()
                val text = withContext(Dispatchers.IO) { projectStore.readText(settings.projectTreeUri, project, relativePath) }
                _state.update { it.copy(projectBusy = false, projectPreview = text, projectMessage = "已读取最多 100,000 字节的文本预览。") }
            } catch (error: CancellationException) { throw error
            } catch (error: Exception) {
                _state.update { it.copy(projectBusy = false, projectMessage = ManagementContract.failure(error)) }
            }
        }
    }

    fun importProject(uri: Uri, name: String, conflict: String) {
        if (fixture()) { fixtureBlocked(); return }
        if (_state.value.projectBusy) return
        scope.launch {
            _state.update { it.copy(projectBusy = true, projectMessage = "正在校验 ZIP 并写入临时工程…") }
            try {
                val settings = settingsStore.current()
                val result = withContext(Dispatchers.IO) { projectStore.importZip(settings.projectTreeUri, uri, name, conflict) }
                val suffix = if (result.backupRetained) "；旧工程备份未能自动删除，已保留供人工核对" else ""
                _state.update { it.copy(projectBusy = false, projectMessage = "${result.message}：${result.itemCount} 项，${result.bytes} 字节$suffix") }
                refreshProjectRoots()
            } catch (error: CancellationException) { throw error
            } catch (error: Exception) {
                _state.update { it.copy(projectBusy = false, projectMessage = ManagementContract.failure(error)) }
            }
        }
    }

    fun exportProject(uri: Uri, name: String) {
        if (fixture()) { fixtureBlocked(); return }
        if (_state.value.projectBusy) return
        scope.launch {
            _state.update { it.copy(projectBusy = true, projectMessage = "正在导出工程 ZIP…") }
            try {
                val settings = settingsStore.current()
                val result = withContext(Dispatchers.IO) { projectStore.exportZip(settings.projectTreeUri, name, uri) }
                _state.update { it.copy(projectBusy = false, projectMessage = "${result.message}：${result.itemCount} 项，${result.bytes} 字节") }
            } catch (error: CancellationException) { throw error
            } catch (error: Exception) {
                _state.update { it.copy(projectBusy = false, projectMessage = ManagementContract.failure(error)) }
            }
        }
    }
}
