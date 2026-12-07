package io.github.amorfati.actovo.shizuku

import java.io.File

/** Handles stay private to a single supervisor thread. No Android system API is emulated. */
object NativeCommand {
    const val RUNNING = -1000
    private const val LIBRARY = "actovo_exec"
    private var loaded = false
    @Synchronized fun initialize(directory: String? = null) {
        if (loaded) return
        val file = directory?.let { File(it, System.mapLibraryName(LIBRARY)) }
        if (file != null && file.isFile) System.load(file.absolutePath) else System.loadLibrary(LIBRARY)
        loaded = true
    }
    @JvmStatic external fun spawn(command: ByteArray, workdir: ByteArray, environment: Array<ByteArray>, tty: Boolean): Long
    @JvmStatic external fun read(handle: Long, stream: Int): ByteArray?
    @JvmStatic external fun write(handle: Long, bytes: ByteArray, offset: Int): Int
    @JvmStatic external fun closeInput(handle: Long)
    @JvmStatic external fun poll(handle: Long): Int
    @JvmStatic external fun terminate(handle: Long)
    @JvmStatic external fun release(handle: Long)
}
