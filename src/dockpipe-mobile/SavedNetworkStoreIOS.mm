#import <LocalAuthentication/LocalAuthentication.h>
#import <Security/Security.h>

#include "SavedNetworkStore.h"

#include <QByteArrayView>
#include <QCoreApplication>
#include <QCryptographicHash>

namespace {
NSString *const pendingRevocationService = @"com.dockpipe.mobile.pending-revocation";

NSString *credentialService(SavedNetworkStore::Record record)
{
    return record == SavedNetworkStore::Record::PendingDevice
        ? @"com.dockpipe.mobile.pending-device" : @"com.dockpipe.mobile.network-enrollment";
}

NSString *directoryService(SavedNetworkStore::Record record)
{
    return record == SavedNetworkStore::Record::PendingDevice
        ? @"com.dockpipe.mobile.pending-device-directory" : @"com.dockpipe.mobile.network-directory";
}

NSMutableDictionary *query(NSString *service, const QString &origin = {})
{
    NSMutableDictionary *attributes = [@{
        (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
        (__bridge id)kSecAttrService: service,
        (__bridge id)kSecAttrSynchronizable: @NO
    } mutableCopy];

    if (!origin.isEmpty())
        attributes[(__bridge id)kSecAttrAccount] = origin.toNSString();

    return attributes;
}

OSStatus addToDirectory(const QString &origin, SavedNetworkStore::Record record)
{
    NSMutableDictionary *attributes = query(directoryService(record), origin);
    attributes[(__bridge id)kSecAttrAccessible] = (__bridge id)kSecAttrAccessibleWhenUnlockedThisDeviceOnly;
    attributes[(__bridge id)kSecValueData] = [NSData data];
    return SecItemAdd((__bridge CFDictionaryRef)attributes, nullptr);
}

NSData *enrollmentFingerprint(const char *bytes, qsizetype size)
{
    const QByteArray digest = QCryptographicHash::hash(QByteArrayView(bytes, size), QCryptographicHash::Sha256);
    return [NSData dataWithBytes:digest.constData() length:NSUInteger(digest.size())];
}

QString message(const char *text)
{
    return QCoreApplication::translate("SavedNetworkStore", text);
}

SavedNetworkStore::PendingRevocation pendingRevocationIdentity(NSDictionary *attributes)
{
    NSData *metadata = attributes[(__bridge id)kSecAttrGeneric];
    if (![metadata isKindOfClass:NSData.class] || metadata.length > 8192)
        return {};

    const auto fields = QJsonDocument::fromJson(QByteArray::fromNSData(metadata)).array();
    if (fields.size() != 3)
        return {};

    const SavedNetworkStore::PendingRevocation identity{
        fields.at(0).toString(), fields.at(1).toString(), fields.at(2).toString()
    };
    NSString *account = attributes[(__bridge id)kSecAttrAccount];
    if (!identity.isValid() || ![account isKindOfClass:NSString.class] || identity.key() != QString::fromNSString(account))
        return {};

    return identity;
}
}

namespace SavedNetworkStore {
bool supported()
{
    return true;
}

QString availabilityError()
{
    @autoreleasepool {
        LAContext *context = [[LAContext alloc] init];
        if (![context canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:nullptr])
            return message("Set up Face ID or Touch ID before pairing a network.");

        return {};
    }
}

QStringList networks(QString &error, Record record)
{
    @autoreleasepool {
        NSMutableDictionary *attributes = query(directoryService(record));
        LAContext *context = [[LAContext alloc] init];
        context.interactionNotAllowed = YES;
        attributes[(__bridge id)kSecUseAuthenticationContext] = context;
        attributes[(__bridge id)kSecReturnAttributes] = @YES;
        attributes[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitAll;

        CFTypeRef result = nullptr;
        const OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)attributes, &result);
        if (status == errSecItemNotFound)
            return {};

        if (status != errSecSuccess) {
            error = message("Could not list saved networks. Unlock your iPhone and try again.");
            return {};
        }

        NSArray<NSDictionary *> *items = CFBridgingRelease(result);
        QStringList origins;
        for (NSDictionary *item in items) {
            NSString *account = item[(__bridge id)kSecAttrAccount];
            if (account.length > 0)
                origins.append(QString::fromNSString(account));
        }

        origins.sort(Qt::CaseInsensitive);
        return origins;
    }
}

QMap<QString, QString> enrollmentFingerprints()
{
    @autoreleasepool {
        NSMutableDictionary *attributes = query(credentialService(Record::Enrollment));
        LAContext *context = [[LAContext alloc] init];
        context.interactionNotAllowed = YES;
        attributes[(__bridge id)kSecUseAuthenticationContext] = context;
        attributes[(__bridge id)kSecReturnAttributes] = @YES;
        attributes[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitAll;

        CFTypeRef result = nullptr;
        if (SecItemCopyMatching((__bridge CFDictionaryRef)attributes, &result) != errSecSuccess)
            return {};

        NSArray<NSDictionary *> *items = CFBridgingRelease(result);
        QMap<QString, QString> fingerprints;
        for (NSDictionary *item in items) {
            NSString *origin = item[(__bridge id)kSecAttrAccount];
            NSData *fingerprint = item[(__bridge id)kSecAttrGeneric];
            if (origin.length > 0 && [fingerprint isKindOfClass:NSData.class] && fingerprint.length == 32)
                fingerprints.insert(QString::fromNSString(origin), QString::fromLatin1(QByteArray::fromNSData(fingerprint).toHex()));
        }

        return fingerprints;
    }
}

QString save(const QString &origin, const char *enrollment, int size, Record record)
{
    @autoreleasepool {
        if (origin.isEmpty() || size <= 0)
            return message("The network enrollment is missing.");

        const QString error = availabilityError();
        if (!error.isEmpty())
            return error;

        SecAccessControlRef access = SecAccessControlCreateWithFlags(kCFAllocatorDefault,
            kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly, kSecAccessControlBiometryCurrentSet, nullptr);
        if (!access)
            return message("Could not protect the network enrollment in Keychain.");

        NSMutableDictionary *attributes = query(credentialService(record), origin);
        attributes[(__bridge id)kSecAttrAccessControl] = CFBridgingRelease(access);
        if (record == Record::Enrollment)
            attributes[(__bridge id)kSecAttrGeneric] = enrollmentFingerprint(enrollment, size);
        attributes[(__bridge id)kSecValueData] = [NSData dataWithBytesNoCopy:const_cast<char *>(enrollment)
            length:NSUInteger(size) freeWhenDone:NO];

        const OSStatus status = SecItemAdd((__bridge CFDictionaryRef)attributes, nullptr);
        if (status != errSecSuccess && status != errSecDuplicateItem)
            return message("Keychain could not save the network enrollment.");

        const OSStatus indexed = addToDirectory(origin, record);
        if (indexed != errSecSuccess && indexed != errSecDuplicateItem) {
            if (status == errSecSuccess)
                SecItemDelete((__bridge CFDictionaryRef)query(credentialService(record), origin));

            return message("Keychain could not add the network to the saved list.");
        }

        if (status == errSecDuplicateItem) {
            return record == Record::PendingDevice
                ? message("Continue the existing pairing from Pending networks.")
                : message("This network is already saved. Unlock it from Saved networks.");
        }

        return {};
    }
}

QByteArray unlock(const QString &origin, QString &error, Record record)
{
    @autoreleasepool {
        if (origin.isEmpty()) {
            error = message("The saved network has no broker address.");
            return {};
        }

        LAContext *context = [[LAContext alloc] init];
        context.localizedReason = message("Unlock this Dockpipe network").toNSString();
        context.localizedFallbackTitle = @"";

        NSMutableDictionary *attributes = query(credentialService(record), origin);
        attributes[(__bridge id)kSecUseAuthenticationContext] = context;
        attributes[(__bridge id)kSecReturnData] = @YES;
        if (record == Record::Enrollment) {
            attributes[(__bridge id)kSecReturnAttributes] = @YES;
            attributes[(__bridge id)kSecReturnPersistentRef] = @YES;
        }
        attributes[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;

        CFTypeRef result = nullptr;
        const OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)attributes, &result);
        if (status != errSecSuccess) {
            [context invalidate];
            if (status != errSecUserCanceled) {
                error = status == errSecItemNotFound
                    ? message("This enrollment is no longer available. Remove the saved entry and pair again.")
                    : message("Could not unlock this network with Face ID or Touch ID.");
            }
            return {};
        }

        NSData *enrollment = nil;
        if (record == Record::Enrollment) {
            NSDictionary *item = CFBridgingRelease(result);
            enrollment = item[(__bridge id)kSecValueData];
            NSData *reference = item[(__bridge id)kSecValuePersistentRef];
            if (reference && enrollment.length > 0 && !item[(__bridge id)kSecAttrGeneric]) {
                // Upgrade the same authenticated Keychain item, even if the
                // saved network is later removed and recreated at this origin.
                NSDictionary *entry = @{
                    (__bridge id)kSecValuePersistentRef: reference,
                    (__bridge id)kSecUseAuthenticationContext: context,
                };
                NSData *fingerprint = enrollmentFingerprint(static_cast<const char *>(enrollment.bytes), qsizetype(enrollment.length));
                NSDictionary *metadata = @{(__bridge id)kSecAttrGeneric: fingerprint};
                SecItemUpdate((__bridge CFDictionaryRef)entry, (__bridge CFDictionaryRef)metadata);
            }
        } else {
            enrollment = CFBridgingRelease(result);
        }

        [context invalidate];
        return QByteArray::fromNSData(enrollment);
    }
}

QString remove(const QString &origin, Record record)
{
    @autoreleasepool {
        if (origin.isEmpty())
            return message("The saved network has no broker address.");

        const OSStatus status = SecItemDelete((__bridge CFDictionaryRef)query(credentialService(record), origin));
        if (status != errSecSuccess && status != errSecItemNotFound)
            return message("Could not remove this network from Keychain. Try again.");

        const OSStatus indexed = SecItemDelete((__bridge CFDictionaryRef)query(directoryService(record), origin));
        if (indexed != errSecSuccess && indexed != errSecItemNotFound)
            return message("The enrollment was erased. Try removing its entry again.");

        return {};
    }
}

QMap<QString, PendingRevocation> pendingRevocations(QString &error)
{
    @autoreleasepool {
        NSMutableDictionary *attributes = query(pendingRevocationService);
        LAContext *context = [[LAContext alloc] init];
        context.interactionNotAllowed = YES;
        attributes[(__bridge id)kSecUseAuthenticationContext] = context;
        attributes[(__bridge id)kSecReturnAttributes] = @YES;
        attributes[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitAll;

        CFTypeRef result = nullptr;
        const OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)attributes, &result);
        if (status == errSecItemNotFound)
            return {};

        if (status != errSecSuccess) {
            error = message("Could not list pending session revocations. Unlock your iPhone and try again.");
            return {};
        }

        NSArray<NSDictionary *> *items = CFBridgingRelease(result);
        if (items.count > NSUInteger(maxPendingRevocations)) {
            error = message("The saved session revocation list exceeds its limit.");
            return {};
        }

        QMap<QString, PendingRevocation> records;
        for (NSDictionary *attributes in items) {
            const auto identity = pendingRevocationIdentity(attributes);
            if (!identity.origin.isEmpty())
                records.insert(identity.key(), identity);
        }

        if (NSUInteger(records.size()) != items.count)
            error = message("A saved session revocation record is invalid.");

        return records;
    }
}

QString savePendingRevocation(const PendingRevocation &identity, const char *recovery, int size)
{
    @autoreleasepool {
        if (!identity.isValid() || !recovery || size <= 0 || size > maxRecoveryBytes)
            return message("The session revocation recovery is invalid.");

        QString error;
        const auto records = pendingRevocations(error);
        if (!error.isEmpty())
            return error;

        const QString key = identity.key();
        if (records.contains(key))
            return {};
        if (records.size() >= maxPendingRevocations)
            return message("The saved session revocation list is full.");

        SecAccessControlRef access = SecAccessControlCreateWithFlags(kCFAllocatorDefault,
            kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly, kSecAccessControlBiometryCurrentSet, nullptr);
        if (!access)
            return message("Could not protect session revocation recovery in Keychain.");

        NSData *metadata = identity.metadata().toNSData();
        NSMutableDictionary *attributes = query(pendingRevocationService, key);
        attributes[(__bridge id)kSecAttrAccessControl] = CFBridgingRelease(access);
        attributes[(__bridge id)kSecAttrGeneric] = metadata;
        attributes[(__bridge id)kSecValueData] = [NSData dataWithBytesNoCopy:const_cast<char *>(recovery)
            length:NSUInteger(size) freeWhenDone:NO];

        if (SecItemAdd((__bridge CFDictionaryRef)attributes, nullptr) != errSecSuccess)
            return message("Keychain could not save session revocation recovery.");

        return {};
    }
}

PendingRevocationRead readPendingRevocation(const PendingRevocation &identity)
{
    @autoreleasepool {
        if (!identity.isValid())
            return {{}, message("The session revocation recovery is invalid.")};

        LAContext *context = [[LAContext alloc] init];
        context.localizedReason = message("Retry session revocation for this Dockpipe network").toNSString();
        context.localizedFallbackTitle = @"";

        const QString key = identity.key();
        NSMutableDictionary *attributes = query(pendingRevocationService, key);
        attributes[(__bridge id)kSecUseAuthenticationContext] = context;
        attributes[(__bridge id)kSecReturnAttributes] = @YES;
        attributes[(__bridge id)kSecReturnData] = @YES;
        attributes[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;

        CFTypeRef result = nullptr;
        const OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)attributes, &result);
        [context invalidate];
        if (status == errSecUserCanceled)
            return {};
        if (status != errSecSuccess)
            return {{}, message("Could not unlock session revocation recovery with Face ID or Touch ID.")};

        id attributesWithData = CFBridgingRelease(result);
        if (![attributesWithData isKindOfClass:NSDictionary.class])
            return {{}, message("The session revocation recovery is invalid."), true};

        NSDictionary *item = attributesWithData;
        NSData *recovery = item[(__bridge id)kSecValueData];
        if (pendingRevocationIdentity(item).key() != key || ![recovery isKindOfClass:NSData.class]
                || recovery.length == 0 || recovery.length > maxRecoveryBytes)
            return {{}, message("The session revocation recovery is invalid."), true};

        return {QByteArray::fromNSData(recovery), {}};
    }
}

QString removePendingRevocation(const PendingRevocation &identity)
{
    @autoreleasepool {
        if (!identity.isValid())
            return message("The session revocation recovery is invalid.");

        const OSStatus status = SecItemDelete((__bridge CFDictionaryRef)query(pendingRevocationService, identity.key()));
        if (status != errSecSuccess && status != errSecItemNotFound)
            return message("Could not remove session revocation recovery from Keychain. Try again.");

        return {};
    }
}
}
