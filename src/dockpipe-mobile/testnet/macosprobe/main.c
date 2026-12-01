#include <CoreFoundation/CoreFoundation.h>
#include <Security/Authorization.h>
#include <Security/AuthorizationDB.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

static const char right_name[] = "com.dockpipe.preview.mobile-approval";
static const char receipt_name[] = "macos-authorization-receipt";

static int configured_preview_right(void)
{
    CFDictionaryRef definition = NULL;
    OSStatus status = AuthorizationRightGet(right_name, &definition);
    if (status != errAuthorizationSuccess || !definition)
        return 0;

    CFTypeRef mechanisms = CFDictionaryGetValue(definition, CFSTR("mechanisms"));
    int exact = mechanisms && CFGetTypeID(mechanisms) == CFArrayGetTypeID() &&
        CFArrayGetCount(mechanisms) == 1 &&
        CFEqual(CFArrayGetValueAtIndex(mechanisms, 0), CFSTR("DockpipeMobileApproval:verify-receipt,privileged"));
    CFRelease(definition);

    return exact;
}

static int authorize(void)
{
    if (!configured_preview_right()) {
        fputs("The dedicated Dockpipe approval right is unavailable. No fallback right was requested.\n", stderr);
        return 0;
    }

    AuthorizationRef authorization = NULL;
    OSStatus status = AuthorizationCreate(NULL, kAuthorizationEmptyEnvironment,
        kAuthorizationFlagDefaults, &authorization);
    if (status != errAuthorizationSuccess)
        return 0;

    AuthorizationItem right = {right_name, 0, NULL, 0};
    AuthorizationRights requested = {1, &right};
    AuthorizationRights *granted = NULL;
    status = AuthorizationCopyRights(authorization, &requested, kAuthorizationEmptyEnvironment,
        kAuthorizationFlagExtendRights, &granted);

    if (status != errAuthorizationSuccess)
        fprintf(stderr, "The dedicated right denied the receipt action (%d).\n", (int)status);

    int allowed = status == errAuthorizationSuccess && granted && granted->count == 1 &&
        granted->items[0].name && strcmp(granted->items[0].name, right_name) == 0;
    if (granted)
        AuthorizationFreeItemSet(granted);

    AuthorizationFree(authorization, kAuthorizationFlagDestroyRights);

    return allowed;
}

int main(int argc, char **argv)
{
    if (argc != 2)
        return 2;

    int directory = open(argv[1], O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    if (directory < 0)
        return 2;

    struct stat state;
    if (fstat(directory, &state) != 0 || state.st_uid != getuid() || (state.st_mode & 0777) != 0700) {
        close(directory);
        return 2;
    }

    if (!authorize()) {
        close(directory);
        return 1;
    }

    int file = openat(directory, receipt_name, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    if (file < 0) {
        close(directory);
        return 1;
    }

    static const char text[] = "write-test-receipt authorized by macOS Authorization Services\n";
    ssize_t written = write(file, text, sizeof(text) - 1);
    int closed = close(file);
    int success = written == (ssize_t)(sizeof(text) - 1) && closed == 0;
    if (!success)
        unlinkat(directory, receipt_name, 0);

    close(directory);

    return success ? 0 : 1;
}
