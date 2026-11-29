#import "FixtureVerifier.h"
#import <Security/AuthorizationPlugin.h>

#include <fcntl.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

typedef struct {
    const AuthorizationCallbacks *callbacks;
    AuthorizationEngineRef engine;
} ReceiptMechanism;

static NSData *read_private_file(int directory, const char *name, uid_t owner, size_t limit)
{
    int file = openat(directory, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
    if (file < 0)
        return nil;

    struct stat state;
    if (fstat(file, &state) != 0 || !S_ISREG(state.st_mode) || state.st_uid != owner ||
        (state.st_mode & 0777) != 0600 || state.st_size <= 0 || (uint64_t)state.st_size > limit) {
        close(file);
        return nil;
    }

    NSMutableData *data = [NSMutableData dataWithLength:(NSUInteger)state.st_size];
    ssize_t size = read(file, data.mutableBytes, data.length);
    close(file);
    if (size != state.st_size)
        return nil;

    return data;
}

static NSDictionary *read_json(NSData *data)
{
    if (!data)
        return nil;

    id decoded = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
    return [decoded isKindOfClass:NSDictionary.class] ? decoded : nil;
}

static NSData *decode_field(NSDictionary *dictionary, NSString *name)
{
    id field = dictionary[name];
    if (![field isKindOfClass:NSString.class])
        return nil;

    return [[NSData alloc] initWithBase64EncodedString:field options:0];
}

static BOOL verify_envelope(int directory)
{
    NSDictionary *policy = read_json(read_private_file(directory, "policy.json", 0, 4096));
    NSData *brokerKey = decode_field(policy, @"BrokerKey");
    NSString *spoolPath = policy[@"Spool"];
    NSNumber *owner = policy[@"OwnerUID"];
    if (brokerKey.length != 65 || ![spoolPath isKindOfClass:NSString.class] ||
        !spoolPath.isAbsolutePath || ![owner isKindOfClass:NSNumber.class] ||
        owner.longLongValue <= 0 || owner.unsignedLongLongValue > UINT32_MAX)
        return NO;

    uid_t uid = (uid_t)owner.unsignedIntValue;
    int spool = open(spoolPath.fileSystemRepresentation, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    if (spool < 0)
        return NO;

    struct stat state;
    BOOL privateSpool = fstat(spool, &state) == 0 && state.st_uid == uid && (state.st_mode & 0777) == 0700;
    NSData *response = privateSpool ? read_private_file(spool, "macos-envelope.json", uid, 8192) : nil;
    close(spool);

    NSDictionary *envelope = read_json(response);
    NSData *ticket = decode_field(envelope, @"Ticket");
    NSData *brokerSignature = decode_field(envelope, @"BrokerSignature");
    if (!DockpipeVerifySignature(ticket, brokerKey, brokerSignature))
        return NO;

    NSDictionary *proof = read_json(ticket);
    NSData *payload = decode_field(proof, @"Payload");
    NSData *phoneKey = decode_field(proof, @"PhoneKey");
    NSData *phoneSignature = decode_field(proof, @"Signature");
    if (!payload || !phoneKey || !phoneSignature)
        return NO;

    return DockpipeVerifyReceiptApproval(@{@"Payload": payload, @"PhoneKey": phoneKey}, phoneSignature, NSDate.date);
}

static BOOL consume_receipt_approval(void)
{
    // The installed policy pins the local preview broker. Only this mechanism
    // controls the replay marker, independent of the broker's request state.
    int directory = open("/var/db/com.dockpipe.preview.mobile-approval",
        O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    if (directory < 0)
        return NO;

    struct stat state;
    if (fstat(directory, &state) != 0 || state.st_uid != 0 || (state.st_mode & 0777) != 0700 ||
        !verify_envelope(directory)) {
        close(directory);
        return NO;
    }

    // Only one native authorization evaluation may consume this ticket.
    int marker = openat(directory, "consumed", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    close(directory);
    if (marker < 0)
        return NO;

    return close(marker) == 0;
}

static OSStatus plugin_destroy(AuthorizationPluginRef plugin)
{
    (void)plugin;
    return errAuthorizationSuccess;
}

static OSStatus mechanism_create(AuthorizationPluginRef plugin, AuthorizationEngineRef engine,
    AuthorizationMechanismId identifier, AuthorizationMechanismRef *mechanism)
{
    if (strcmp(identifier, "verify-receipt") != 0)
        return errAuthorizationDenied;

    ReceiptMechanism *instance = calloc(1, sizeof(*instance));
    if (!instance)
        return errAuthorizationInternal;

    instance->callbacks = (const AuthorizationCallbacks *)plugin;
    instance->engine = engine;
    *mechanism = (AuthorizationMechanismRef)instance;

    return errAuthorizationSuccess;
}

static OSStatus mechanism_invoke(AuthorizationMechanismRef mechanism)
{
    ReceiptMechanism *instance = (ReceiptMechanism *)mechanism;
    @autoreleasepool {
        AuthorizationResult result = consume_receipt_approval() ? kAuthorizationResultAllow : kAuthorizationResultDeny;
        return instance->callbacks->SetResult(instance->engine, result);
    }
}

static OSStatus mechanism_deactivate(AuthorizationMechanismRef mechanism)
{
    ReceiptMechanism *instance = (ReceiptMechanism *)mechanism;
    return instance->callbacks->DidDeactivate(instance->engine);
}

static OSStatus mechanism_destroy(AuthorizationMechanismRef mechanism)
{
    free(mechanism);
    return errAuthorizationSuccess;
}

OSStatus AuthorizationPluginCreate(const AuthorizationCallbacks *callbacks, AuthorizationPluginRef *plugin,
    const AuthorizationPluginInterface **interface)
{
    static const AuthorizationPluginInterface implementation = {
        kAuthorizationPluginInterfaceVersion,
        plugin_destroy,
        mechanism_create,
        mechanism_invoke,
        mechanism_deactivate,
        mechanism_destroy
    };
    *plugin = (AuthorizationPluginRef)callbacks;
    *interface = &implementation;

    return errAuthorizationSuccess;
}
