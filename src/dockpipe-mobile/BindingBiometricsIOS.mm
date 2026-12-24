#import <LocalAuthentication/LocalAuthentication.h>
#import <Security/Security.h>

#include "BindingBiometrics.h"

namespace {

NSData *keyTag()
{
    return [@"com.dockpipe.mobile.binding.v1" dataUsingEncoding:NSUTF8StringEncoding];
}

// The private key is never exported. Only an explicit review can provision a
// missing key. A subsequent signing attempt must use the existing enrollment.
SecKeyRef copySigningKey(LAContext *context, bool provision)
{
    NSDictionary *lookup = @{
        (__bridge id)kSecClass: (__bridge id)kSecClassKey,
        (__bridge id)kSecAttrKeyClass: (__bridge id)kSecAttrKeyClassPrivate,
        (__bridge id)kSecAttrKeyType: (__bridge id)kSecAttrKeyTypeECSECPrimeRandom,
        (__bridge id)kSecAttrApplicationTag: keyTag(),
        (__bridge id)kSecAttrTokenID: (__bridge id)kSecAttrTokenIDSecureEnclave,
        (__bridge id)kSecUseAuthenticationContext: context,
        (__bridge id)kSecReturnRef: @YES
    };
    CFTypeRef result = nullptr;
    const OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)lookup, &result);
    if (status == errSecSuccess)
        return (SecKeyRef)result;
    if (!provision || status != errSecItemNotFound)
        return nullptr;

    SecAccessControlRef access = SecAccessControlCreateWithFlags(kCFAllocatorDefault,
        kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly,
        kSecAccessControlPrivateKeyUsage | kSecAccessControlBiometryCurrentSet, nullptr);
    if (!access)
        return nullptr;

    NSDictionary *attributes = @{
        (__bridge id)kSecAttrKeyType: (__bridge id)kSecAttrKeyTypeECSECPrimeRandom,
        (__bridge id)kSecAttrKeySizeInBits: @256,
        (__bridge id)kSecAttrTokenID: (__bridge id)kSecAttrTokenIDSecureEnclave,
        (__bridge id)kSecPrivateKeyAttrs: @{
            (__bridge id)kSecAttrIsPermanent: @YES,
            (__bridge id)kSecAttrApplicationTag: keyTag(),
            (__bridge id)kSecAttrAccessControl: (__bridge id)access
        }
    };
    SecKeyRef key = SecKeyCreateRandomKey((__bridge CFDictionaryRef)attributes, nullptr);
    CFRelease(access);
    return key;
}

}

QByteArray bindingPublicKey()
{
    @autoreleasepool {
        LAContext *context = [[LAContext alloc] init];
        context.interactionNotAllowed = YES;
        SecKeyRef key = copySigningKey(context, true);
        if (!key)
            return {};

        SecKeyRef publicKey = SecKeyCopyPublicKey(key);
        CFRelease(key);
        if (!publicKey)
            return {};

        NSData *encoded = CFBridgingRelease(SecKeyCopyExternalRepresentation(publicKey, nullptr));
        CFRelease(publicKey);
        return encoded ? QByteArray::fromNSData(encoded) : QByteArray{};
    }
}

QByteArray signBindingApproval(const QByteArray &challenge, bool enrollment)
{
    @autoreleasepool {
        LAContext *context = [[LAContext alloc] init];
        context.localizedFallbackTitle = @"";
        context.touchIDAuthenticationAllowableReuseDuration = 0;
        context.localizedReason = enrollment ? @"Enroll this device for Dockpipe workflow approvals"
                                             : @"Approve this Dockpipe workflow once";
        if (![context canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:nullptr])
            return {};

        SecKeyRef key = copySigningKey(context, false);
        if (!key)
            return {};

        NSData *signature = CFBridgingRelease(SecKeyCreateSignature(key,
            kSecKeyAlgorithmECDSASignatureMessageX962SHA256, (__bridge CFDataRef)challenge.toNSData(), nullptr));
        CFRelease(key);
        [context invalidate];
        return signature ? QByteArray::fromNSData(signature) : QByteArray{};
    }
}
