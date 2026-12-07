package com.refledger.mobile;

import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.text.TextUtils;
import com.getcapacitor.JSArray;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONException;

@CapacitorPlugin(name = "SmsComposer")
public class SmsComposerPlugin extends Plugin {
    @PluginMethod
    public void open(PluginCall call) {
        JSArray recipients = call.getArray("recipients");
        String message = call.getString("message");
        if (recipients == null || recipients.length() == 0 || message == null ||
                message.trim().isEmpty() || message.length() > 500) {
            call.reject("A recipient and a message of up to 500 characters are required.");
            return;
        }

        List<String> numbers = new ArrayList<>();
        try {
            for (int i = 0; i < recipients.length(); i++) {
                String number = recipients.getString(i);
                if (!number.matches("\\+[1-9]\\d{7,14}")) {
                    call.reject("Invalid recipient phone number.");
                    return;
                }
                numbers.add(number);
            }
        } catch (JSONException error) {
            call.reject("Invalid recipients.", error);
            return;
        }

        Intent intent = new Intent(Intent.ACTION_SENDTO, Uri.parse("smsto:" + TextUtils.join(";", numbers)));
        intent.putExtra("sms_body", message);
        getActivity().runOnUiThread(() -> {
            try {
                getActivity().startActivity(intent);
                call.resolve();
            } catch (ActivityNotFoundException error) {
                call.reject("No messaging app is available.", error);
            }
        });
    }
}
