package com.refledger.mobile;

import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Build;
import androidx.core.app.NotificationCompat;
import com.google.firebase.messaging.FirebaseMessagingService;
import com.google.firebase.messaging.RemoteMessage;
import java.util.Map;

public class GamePushService extends FirebaseMessagingService {
    static final String CHANNEL = "pending_games";
    static final int ID = 710000;

    static void channel(NotificationManager manager) {
        if (Build.VERSION.SDK_INT >= 26) {
            manager.createNotificationChannel(new NotificationChannel(CHANNEL, "Pending games",
                NotificationManager.IMPORTANCE_DEFAULT));
        }
    }


    @Override public void onMessageReceived(RemoteMessage message) {
        Map<String, String> data = message.getData();
        SharedPreferences state = GamePushPlugin.prefs(this);
        String binding = state.getString("binding", "");
        String event = data.get("event");
        String day = data.get("day"), body = data.get("body");
        if (binding.isEmpty() || !binding.equals(data.get("binding")) || body == null || day == null
            || (event == null ? day.compareTo(state.getString("shown", "")) <= 0
                              : state.contains("alert:" + event))) return;
        NotificationManager manager = getSystemService(NotificationManager.class);
        channel(manager);
        Intent open = new Intent(this, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent tap = PendingIntent.getActivity(this, ID, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        try {
            manager.notify(event, ID, new NotificationCompat.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_pending_games)
                .setContentTitle(event == null ? "Ref Ledger · Pending games in the next 48 hours"
                                               : "Ref Ledger · Pending game update")
                .setContentText(body).setStyle(new NotificationCompat.BigTextStyle().bigText(body))
                .setVisibility(NotificationCompat.VISIBILITY_PRIVATE).setAutoCancel(true).setContentIntent(tap).build());
            SharedPreferences.Editor edit = state.edit();
            long now = System.currentTimeMillis();
            for (String key : state.getAll().keySet()) {
                if (key.startsWith("alert:") && now - state.getLong(key, 0) > 172800000L) {
                    manager.cancel(key.substring(6), ID);
                    edit.remove(key);
                }
            }
            if (event == null) edit.putString("shown", day);
            else edit.putLong("alert:" + event, now);
            edit.apply();
        } catch (SecurityException denied) {
            // The user revoked notification permission.
        }
    }
}
