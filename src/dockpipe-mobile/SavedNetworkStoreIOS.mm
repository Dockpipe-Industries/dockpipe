#import <LocalAuthentication/LocalAuthentication.h>
#import <Security/Security.h>

#include "SavedNetworkStore.h"

#include <QCoreApplication>

namespace {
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

QString message(const char *text)
{
    return QCoreApplication::translate("SavedNetworkStore", text);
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
        attributes[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;

        CFTypeRef result = nullptr;
        const OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)attributes, &result);
        [context invalidate];

        if (status == errSecUserCanceled)
            return {};

        if (status != errSecSuccess) {
            error = status == errSecItemNotFound
                ? message("This enrollment is no longer available. Remove the saved entry and pair again.")
                : message("Could not unlock this network with Face ID or Touch ID.");
            return {};
        }

        NSData *enrollment = CFBridgingRelease(result);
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
}
