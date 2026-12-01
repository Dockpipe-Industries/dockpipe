#import <LocalAuthentication/LocalAuthentication.h>
#import <Security/Security.h>

#include "dockpipe_mobile_transport.h"

#include <QByteArray>
#include <QCoreApplication>
#include <QString>

QString runFaceIdApprovalTest(const QString &hostPlatform, quint64 session)
{
    const bool hostTest = !hostPlatform.isEmpty();
    @autoreleasepool {
        LAContext *context = [[LAContext alloc] init];
        context.localizedFallbackTitle = @"";
        context.localizedReason = QCoreApplication::translate("FaceIdApprovalTest",
            "Approve this Dockpipe test request").toNSString();
        if (![context canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:nullptr]
            || context.biometryType != LABiometryTypeFaceID) {
            return QCoreApplication::translate("FaceIdApprovalTest",
                "Face ID is unavailable. Check Settings → Face ID & Passcode on your iPhone.");
        }

        CFErrorRef error = nullptr;
        SecAccessControlRef access = SecAccessControlCreateWithFlags(kCFAllocatorDefault,
            kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly,
            kSecAccessControlPrivateKeyUsage | kSecAccessControlBiometryCurrentSet, &error);
        if (!access) {
            if (error)
                CFRelease(error);
            return QCoreApplication::translate("FaceIdApprovalTest", "Could not protect the test signing key.");
        }

        NSDictionary *attributes = @{
            (__bridge id)kSecAttrKeyType: (__bridge id)kSecAttrKeyTypeECSECPrimeRandom,
            (__bridge id)kSecAttrKeySizeInBits: @256,
            (__bridge id)kSecAttrTokenID: (__bridge id)kSecAttrTokenIDSecureEnclave,
            (__bridge id)kSecUseAuthenticationContext: context,
            (__bridge id)kSecPrivateKeyAttrs: @{
                (__bridge id)kSecAttrIsPermanent: @NO,
                (__bridge id)kSecAttrAccessControl: (__bridge id)access
            }
        };
        SecKeyRef privateKey = SecKeyCreateRandomKey((__bridge CFDictionaryRef)attributes, &error);
        CFRelease(access);
        if (!privateKey) {
            if (error)
                CFRelease(error);
            return QCoreApplication::translate("FaceIdApprovalTest", "Could not create a Secure Enclave test key.");
        }

        SecKeyRef publicKey = SecKeyCopyPublicKey(privateKey);
        NSData *publicBytes = publicKey
            ? CFBridgingRelease(SecKeyCopyExternalRepresentation(publicKey, nullptr)) : nil;
        if (publicKey)
            CFRelease(publicKey);

        QByteArray key = QByteArray::fromNSData(publicBytes);
        char *encoded = DockpipeMobileApprovalTestChallenge(key.data(), int(key.size()), hostTest ? 1 : 0, session);
        const QByteArray challenge = QByteArray::fromBase64(QByteArray(encoded));
        DockpipeMobileFree(encoded);
        if (challenge.isEmpty()) {
            CFRelease(privateKey);
            return QCoreApplication::translate("FaceIdApprovalTest", "Could not prepare the test approval.");
        }

        CFDataRef signedBytes = SecKeyCreateSignature(privateKey, kSecKeyAlgorithmECDSASignatureMessageX962SHA256,
            (__bridge CFDataRef)challenge.toNSData(), &error);
        CFRelease(privateKey);
        [context invalidate];
        if (!signedBytes) {
            DockpipeMobileApprovalTestVerify(nullptr, 0);
            if (error)
                CFRelease(error);
            return QCoreApplication::translate("FaceIdApprovalTest", "Face ID approval did not complete.");
        }

        QByteArray signature = QByteArray::fromNSData(CFBridgingRelease(signedBytes));
        if (!DockpipeMobileApprovalTestVerify(signature.data(), int(signature.size()))) {
            return hostTest
                ? QCoreApplication::translate("FaceIdApprovalTest", "The phone could not confirm the result. Check the receipt on the test host.")
                : QCoreApplication::translate("FaceIdApprovalTest", "The test signature did not verify. Try again.");
        }

        if (hostPlatform == QStringLiteral("darwin"))
            return QCoreApplication::translate("FaceIdApprovalTest", "macOS authorized the action. The test host wrote the receipt.");

        return hostTest
            ? QCoreApplication::translate("FaceIdApprovalTest", "Linux PAM approved the action. The test host wrote the receipt.")
            : QCoreApplication::translate("FaceIdApprovalTest", "Face ID approved the test. Signature verified.");
    }
}
