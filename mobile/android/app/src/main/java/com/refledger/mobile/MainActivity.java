package com.refledger.mobile;

import android.os.Bundle;
import com.getcapacitor.BridgeActivity;

public class MainActivity extends BridgeActivity {
    @Override
    public void onCreate(Bundle state) {
        registerPlugin(GamePushPlugin.class);
        registerPlugin(SmsComposerPlugin.class);
        registerPlugin(PhoneDialerPlugin.class);
        super.onCreate(state);
    }
}
