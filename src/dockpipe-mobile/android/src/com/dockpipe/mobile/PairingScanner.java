package com.dockpipe.mobile;

import android.app.Activity;
import android.content.Context;
import android.os.Looper;

import com.google.android.gms.tasks.Tasks;
import com.google.mlkit.vision.barcode.common.Barcode;
import com.google.mlkit.vision.codescanner.GmsBarcodeScannerOptions;
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning;

import java.util.concurrent.TimeUnit;

public final class PairingScanner {
    private PairingScanner() {}

    // Called on the Qt worker pool. Play services owns camera access and UI.
    public static String scan(Context context) {
        if (!(context instanceof Activity) || Looper.myLooper() == Looper.getMainLooper())
            return "";

        Activity activity = (Activity) context;
        if (activity.isFinishing() || activity.isDestroyed())
            return "";

        try {
            GmsBarcodeScannerOptions options = new GmsBarcodeScannerOptions.Builder()
                .setBarcodeFormats(Barcode.FORMAT_QR_CODE)
                .build();
            Barcode barcode = Tasks.await(GmsBarcodeScanning.getClient(activity, options).startScan(),
                                          90, TimeUnit.SECONDS);
            String value = barcode.getRawValue();
            if (value != null && value.length() <= 4096)
                return value;
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
        } catch (Exception unavailable) {
            return "";
        }
        return "";
    }
}
