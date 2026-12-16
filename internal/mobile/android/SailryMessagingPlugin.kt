package dev.mygo

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.os.IBinder
import org.json.JSONObject

// The existing Go client owns the connection. Never start another client
// or restore a service after its process or task is gone.
class SailryMessagingService : Service() {
    companion object {
        private const val CHANNEL = "sailry.messaging"
        private const val NOTICE = 0x534d
        var pending: PluginReply? = null
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val reply = pending
        pending = null
        try {
            val title = requireNotNull(intent?.getStringExtra("title"))
            val manager = getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(NotificationChannel(CHANNEL, title, NotificationManager.IMPORTANCE_LOW))
            val open = PendingIntent.getActivity(this, 0, Intent(this, MyGoActivity::class.java),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            val notice = Notification.Builder(this, CHANNEL)
                .setSmallIcon(android.R.drawable.stat_notify_chat)
                .setContentTitle(applicationInfo.loadLabel(packageManager))
                .setContentText(title)
                .setContentIntent(open)
                .setOnlyAlertOnce(true)
                .setOngoing(true)
                .build()
            startForeground(NOTICE, notice)
            reply?.success(null)
        } catch (e: Exception) {
            stopSelf(startId)
            reply?.failure(PluginFailure("MessagingUnavailable"))
        }
        return START_NOT_STICKY
    }
}

class SailryMessagingPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val context = PluginHost.context
        val service = Intent(context, SailryMessagingService::class.java)
        try {
            when (method) {
                "start" -> {
                    check(PluginHost.activity != null)
                    service.putExtra("title", args.getString("title"))
                    checkNotNull(context.startForegroundService(service))
                    SailryMessagingService.pending = reply
                }
                "stop" -> {
                    context.stopService(service)
                    reply.success(null)
                }
                else -> reply.failure(PluginFailure("InvalidRequest"))
            }
        } catch (e: Exception) {
            reply.failure(PluginFailure("MessagingUnavailable"))
        }
    }
}
