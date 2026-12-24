package com.dockpipe.mobile;

import android.app.Activity;
import android.content.Context;
import android.hardware.biometrics.BiometricManager;
import android.hardware.biometrics.BiometricPrompt;
import android.os.Build;
import android.os.CancellationSignal;
import android.os.Looper;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyInfo;
import android.security.keystore.KeyProperties;
import android.util.Base64;

import java.security.KeyFactory;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.Signature;
import java.security.interfaces.ECPublicKey;
import java.security.spec.ECGenParameterSpec;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

// Called from Qt's background operation. The OS prompt and its callbacks
// run on the activity thread. No private key material crosses JNI.
public final class BindingBiometrics {
    private static final String STORE = "AndroidKeyStore";
    private static final String ALIAS = "com.dockpipe.mobile.binding.v1";

    private BindingBiometrics() {}

    private static synchronized KeyStore load() throws Exception {
        KeyStore store = KeyStore.getInstance(STORE);
        store.load(null);
        if (!store.containsAlias(ALIAS)) {
            KeyPairGenerator generator = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, STORE);
            generator.initialize(new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1"))
                .setDigests(KeyProperties.DIGEST_SHA256)
                .setUserAuthenticationRequired(true)
                .setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG)
                .setInvalidatedByBiometricEnrollment(true)
                .build());
            generator.generateKeyPair();
        }

        PrivateKey key = (PrivateKey) store.getKey(ALIAS, null);
        KeyInfo info = KeyFactory.getInstance(key.getAlgorithm(), STORE).getKeySpec(key, KeyInfo.class);
        if (!info.isInsideSecureHardware() || !info.isUserAuthenticationRequired()
                || !info.isUserAuthenticationRequirementEnforcedBySecureHardware()
                || info.getUserAuthenticationType() != KeyProperties.AUTH_BIOMETRIC_STRONG
                || info.getUserAuthenticationValidityDurationSeconds() > 0
                || !info.isInvalidatedByBiometricEnrollment()) {
            throw new SecurityException("Unsupported biometric key policy");
        }
        return store;
    }

    private static void coordinate(byte[] destination, int offset, byte[] value) {
        int start = value.length == 33 && value[0] == 0 ? 1 : 0;
        int size = value.length - start;
        if (size > 32)
            throw new IllegalArgumentException("Expected P-256 coordinate");

        System.arraycopy(value, start, destination, offset + 32 - size, size);
    }

    public static String publicKey() {
        if (Build.VERSION.SDK_INT < 30)
            return "";

        try {
            ECPublicKey key = (ECPublicKey) load().getCertificate(ALIAS).getPublicKey();
            byte[] encoded = new byte[65];
            encoded[0] = 4;
            coordinate(encoded, 1, key.getW().getAffineX().toByteArray());
            coordinate(encoded, 33, key.getW().getAffineY().toByteArray());
            return Base64.encodeToString(encoded, Base64.NO_WRAP);
        } catch (Exception unavailable) {
            return "";
        }
    }

    public static String sign(Context context, String challenge, boolean enrollment) {
        if (Build.VERSION.SDK_INT < 30 || !(context instanceof Activity)
                || Looper.myLooper() == Looper.getMainLooper())
            return "";

        Activity activity = (Activity) context;
        CancellationSignal cancel = new CancellationSignal();
        CountDownLatch done = new CountDownLatch(1);
        AtomicReference<String> result = new AtomicReference<>("");
        try {
            byte[] message = Base64.decode(challenge, Base64.NO_WRAP);
            Signature signer = Signature.getInstance("SHA256withECDSA");
            signer.initSign((PrivateKey) load().getKey(ALIAS, null));
            BiometricPrompt.CryptoObject operation = new BiometricPrompt.CryptoObject(signer);
            activity.runOnUiThread(() -> {
                if (activity.isFinishing() || activity.isDestroyed() || cancel.isCanceled()) {
                    done.countDown();
                    return;
                }

                try {
                    BiometricPrompt prompt = new BiometricPrompt.Builder(activity)
                        .setTitle(enrollment ? "Enroll this device for workflow approvals"
                                             : "Approve Dockpipe workflow once")
                        .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG)
                        .setConfirmationRequired(true)
                        .setNegativeButton("Cancel", activity.getMainExecutor(), (dialog, which) -> done.countDown())
                        .build();
                    prompt.authenticate(operation, cancel, activity.getMainExecutor(),
                        new BiometricPrompt.AuthenticationCallback() {
                            @Override
                            public void onAuthenticationError(int code, CharSequence reason) {
                                done.countDown();
                            }

                            @Override
                            public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult auth) {
                                try {
                                    if (cancel.isCanceled() || auth.getCryptoObject() == null
                                            || auth.getCryptoObject().getSignature() != signer)
                                        return;

                                    signer.update(message);
                                    result.set(Base64.encodeToString(signer.sign(), Base64.NO_WRAP));
                                } catch (Exception rejected) {
                                    result.set("");
                                } finally {
                                    done.countDown();
                                }
                            }
                        });
                } catch (RuntimeException unavailable) {
                    done.countDown();
                }
            });

            if (done.await(60, TimeUnit.SECONDS))
                return result.get();
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
        } catch (Exception unavailable) {
            return "";
        } finally {
            cancel.cancel();
        }
        return "";
    }
}
