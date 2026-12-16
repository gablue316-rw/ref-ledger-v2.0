package com.refledger.mobile;

import android.Manifest;
import android.app.NotificationManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.Build;
import com.getcapacitor.JSObject;
import com.getcapacitor.PermissionState;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import com.getcapacitor.annotation.Permission;
import com.getcapacitor.annotation.PermissionCallback;
import com.google.firebase.FirebaseApp;
import com.google.firebase.messaging.FirebaseMessaging;
import java.util.UUID;

@CapacitorPlugin(name = "GamePush", permissions = {
    @Permission(alias = "notifications", strings = {Manifest.permission.POST_NOTIFICATIONS})
})
public class GamePushPlugin extends Plugin {
    static SharedPreferences prefs(Context context) {
        return context.getSharedPreferences("pending_push", Context.MODE_PRIVATE);
    }

    @PluginMethod
    public void registerDevice(PluginCall call) {
        if (FirebaseApp.getApps(getContext()).isEmpty()) {
            call.reject("This build needs Firebase configuration.");
            return;
        }
        if (Build.VERSION.SDK_INT >= 33 && getPermissionState("notifications") != PermissionState.GRANTED) {
            if (call.getBoolean("prompt", false)) {
                requestPermissionForAlias("notifications", call, "permissionResult");
            } else {
                call.reject("Permission required.");
            }
            return;
        }
        permissionResult(call);
    }

    @PermissionCallback
    private void permissionResult(PluginCall call) {
        NotificationManager manager = getContext().getSystemService(NotificationManager.class);
        GamePushService.channel(manager);
        if ((Build.VERSION.SDK_INT >= 33 && getPermissionState("notifications") != PermissionState.GRANTED)
            || (Build.VERSION.SDK_INT >= 24 && !manager.areNotificationsEnabled())
            || (Build.VERSION.SDK_INT >= 26 && manager.getNotificationChannel(GamePushService.CHANNEL).getImportance() == 0)) {
            call.reject("Allow notifications in Android Settings.");
            return;
        }
        SharedPreferences state = prefs(getContext());
        String binding = state.getString("binding", UUID.randomUUID().toString());
        state.edit().putString("binding", binding).apply();
        FirebaseMessaging.getInstance().getToken().addOnCompleteListener(task -> {
            if (!task.isSuccessful() || !binding.equals(state.getString("binding", ""))) {
                call.reject("Device registration failed.");
                return;
            }
            JSObject data = new JSObject();
            data.put("token", task.getResult());
            data.put("binding", binding);
            call.resolve(data);
        });
    }

    @PluginMethod
    public void forgetDevice(PluginCall call) {
        SharedPreferences state = prefs(getContext());
        JSObject data = new JSObject();
        data.put("binding", state.getString("binding", ""));
        NotificationManager manager = getContext().getSystemService(NotificationManager.class);
        for (String key : state.getAll().keySet()) {
            if (key.startsWith("alert:")) manager.cancel(key.substring(6), GamePushService.ID);
        }
        state.edit().clear().apply();
        manager.cancel(GamePushService.ID);
        call.resolve(data);
    }
}
