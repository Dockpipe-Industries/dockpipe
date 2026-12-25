package com.dockpipe.mobile;

import android.Manifest;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Bundle;
import com.google.firebase.messaging.FirebaseMessaging;
import java.util.concurrent.atomic.AtomicReference;
import org.qtproject.qt.android.bindings.QtActivity;

public class ApprovalActivity extends QtActivity {
    private static final int NOTIFICATIONS = 478;
    private static final AtomicReference<String> reference = new AtomicReference<>("");
    private static volatile String registration = "";

    @Override
    public void onCreate(Bundle state) {
        if (state == null)
            capture(getIntent());
        super.onCreate(state);
    }

    @Override
    public void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        capture(intent);
    }

    private static void capture(Intent intent) {
        if (intent == null)
            return;

        String value = intent.getStringExtra("approval");
        if (value != null && value.matches("[0-9a-f]{64}"))
            reference.set(value);
    }

    public static String takeReference() {
        return reference.getAndSet("");
    }

    public static String token() {
        return registration;
    }

    public void enableNotifications() {
        runOnUiThread(() -> {
            if (Build.VERSION.SDK_INT >= 33 &&
                    checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, NOTIFICATIONS);
                return;
            }

            FirebaseMessaging.getInstance().getToken().addOnCompleteListener(task -> {
                registration = task.isSuccessful() ? task.getResult() : "";
            });
        });
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code == NOTIFICATIONS && results.length > 0 && results[0] == PackageManager.PERMISSION_GRANTED)
            enableNotifications();
    }
}
