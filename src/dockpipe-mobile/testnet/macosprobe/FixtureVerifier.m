#import "FixtureVerifier.h"
#import <CommonCrypto/CommonDigest.h>
#import <Security/Security.h>

BOOL DockpipeVerifyReceiptApproval(NSDictionary *ticket, NSData *signature, NSDate *now)
{
    NSData *payload = ticket[@"Payload"];
    NSData *keyBytes = ticket[@"PhoneKey"];
    if (![payload isKindOfClass:NSData.class] || payload.length == 0 || payload.length > 2048 ||
        ![keyBytes isKindOfClass:NSData.class] || keyBytes.length != 65 ||
        signature.length == 0 || signature.length > 72)
        return NO;

    id value = [NSJSONSerialization JSONObjectWithData:payload options:0 error:NULL];
    if (![value isKindOfClass:NSDictionary.class])
        return NO;

    NSDictionary *envelope = value;
    if (![envelope[@"schema"] isEqual:@"dockpipe.mobile.approval/v1"] ||
        envelope[@"approved"] != (__bridge id)kCFBooleanTrue)
        return NO;

    id requestValue = envelope[@"request"];
    if (![requestValue isKindOfClass:NSDictionary.class])
        return NO;

    NSDictionary *request = requestValue;
    if (![request[@"host_platform"] isEqual:@"darwin"] ||
        ![request[@"operation"] isEqual:@"write-test-receipt"] ||
        ![request[@"operation_digest"] isEqual:@"c7f3056401f48b2533b18432f36d2fa05c34cf3c1320f974f672a72522e217eb"])
        return NO;

    NSString *issuedText = request[@"issued_at"];
    NSString *expiresText = request[@"expires_at"];
    if (![issuedText isKindOfClass:NSString.class] || ![expiresText isKindOfClass:NSString.class])
        return NO;

    NSISO8601DateFormatter *format = [[NSISO8601DateFormatter alloc] init];
    format.formatOptions = NSISO8601DateFormatWithInternetDateTime | NSISO8601DateFormatWithFractionalSeconds;
    NSDate *issued = [format dateFromString:issuedText];
    NSDate *signedExpiry = [format dateFromString:expiresText];
    format.formatOptions = NSISO8601DateFormatWithInternetDateTime;
    issued = issued ?: [format dateFromString:issuedText];
    signedExpiry = signedExpiry ?: [format dateFromString:expiresText];
    if (!issued || !signedExpiry || [now compare:issued] == NSOrderedAscending ||
        [signedExpiry compare:now] != NSOrderedDescending || [signedExpiry timeIntervalSinceDate:issued] > 120)
        return NO;

    unsigned char digest[CC_SHA256_DIGEST_LENGTH];
    CC_SHA256(keyBytes.bytes, (CC_LONG)keyBytes.length, digest);
    NSMutableString *fingerprint = [NSMutableString stringWithCapacity:2 * sizeof(digest)];
    for (size_t index = 0; index < sizeof(digest); index++)
        [fingerprint appendFormat:@"%02x", (unsigned)digest[index]];

    if (![request[@"device_fingerprint"] isEqual:fingerprint])
        return NO;

    return DockpipeVerifySignature(payload, keyBytes, signature);
}

BOOL DockpipeVerifySignature(NSData *payload, NSData *keyBytes, NSData *signature)
{
    if (payload.length == 0 || keyBytes.length != 65 || signature.length == 0 || signature.length > 72)
        return NO;

    NSDictionary *attributes = @{
        (__bridge id)kSecAttrKeyType: (__bridge id)kSecAttrKeyTypeECSECPrimeRandom,
        (__bridge id)kSecAttrKeyClass: (__bridge id)kSecAttrKeyClassPublic,
        (__bridge id)kSecAttrKeySizeInBits: @256
    };
    SecKeyRef key = SecKeyCreateWithData((__bridge CFDataRef)keyBytes, (__bridge CFDictionaryRef)attributes, NULL);
    if (!key)
        return NO;

    BOOL approved = SecKeyVerifySignature(key, kSecKeyAlgorithmECDSASignatureMessageX962SHA256,
        (__bridge CFDataRef)payload, (__bridge CFDataRef)signature, NULL);
    CFRelease(key);

    return approved;
}
