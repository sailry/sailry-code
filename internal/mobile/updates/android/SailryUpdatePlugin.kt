package dev.mygo

import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import java.io.File
import org.json.JSONObject

class SailryUpdatePlugin : MyGoPlugin {
    @Suppress("DEPRECATION")
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val ctx = PluginHost.context
        val dir = File(ctx.cacheDir, "updates")
        if (method == "cache") {
            reply.success(JSONObject().put("path", dir.absolutePath))
            return
        }
        val activity = PluginHost.activity
        val name = args.optString("name")
        if (method != "install" || activity == null || !name.matches(Regex("[0-9a-f]{64}\\.apk"))) {
            reply.failure(PluginFailure("InvalidRequest"))
            return
        }
        val file = File(dir, name)
        val pm = ctx.packageManager
        // Reading the signing certificates can take time on a large archive.
        Thread {
            val valid = runCatching {
                val flags = PackageManager.GET_SIGNATURES
                val apk = pm.getPackageArchiveInfo(file.path, flags) ?: return@runCatching false
                val app = pm.getPackageInfo(ctx.packageName, flags)
                val code = if (Build.VERSION.SDK_INT >= 28) apk.longVersionCode else apk.versionCode.toLong()
                val installed = if (Build.VERSION.SDK_INT >= 28) app.longVersionCode else app.versionCode.toLong()
                apk.packageName == ctx.packageName && code == args.getLong("build") && code > installed &&
                    !app.signatures.isNullOrEmpty() && apk.signatures?.toSet() == app.signatures?.toSet()
            }.getOrDefault(false)
            activity.runOnUiThread {
                if (!valid) {
                    reply.success(JSONObject().put("invalid", true))
                    return@runOnUiThread
                }
                try {
                    check(PluginHost.activity === activity && !activity.isFinishing && !activity.isDestroyed)
                    val permission = !pm.canRequestPackageInstalls()
                    val intent = if (permission) {
                        Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${ctx.packageName}"))
                    } else {
                        val uri = FileProvider.getUriForFile(ctx, ctx.packageName + ".mygo.files", file)
                        Intent(Intent.ACTION_VIEW).setDataAndType(uri, "application/vnd.android.package-archive")
                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    }
                    activity.startActivity(intent)
                    reply.success(JSONObject().put("permission", permission))
                } catch (e: Exception) {
                    reply.failure(PluginFailure("InstallerUnavailable"))
                }
            }
        }.start()
    }
}
