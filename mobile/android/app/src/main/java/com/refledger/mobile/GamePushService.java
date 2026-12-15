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
        String day = data.get("day"), body = data.get("body");
        if (binding.isEmpty() || !binding.equals(data.get("binding")) || body == null || day == null
            || day.compareTo(state.getString("shown", "")) <= 0) return;
        NotificationManager manager = getSystemService(NotificationManager.class);
        channel(manager);
        Intent open = new Intent(this, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent tap = PendingIntent.getActivity(this, ID, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        try {
            manager.notify(ID, new NotificationCompat.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_pending_games)
                .setContentTitle("Ref Ledger · Pending games in the next 48 hours")
                .setContentText(body).setStyle(new NotificationCompat.BigTextStyle().bigText(body))
                .setVisibility(NotificationCompat.VISIBILITY_PRIVATE).setAutoCancel(true).setContentIntent(tap).build());
            state.edit().putString("shown", day).apply();
        } catch (SecurityException denied) {
            // The user revoked notification permission.
        }
    }
}
