#include "ApprovalAlerts.h"

#import <UIKit/UIKit.h>
#import <UserNotifications/UserNotifications.h>
#import <objc/runtime.h>

namespace {
QString registration;
QString reference;

void registered(id, SEL, UIApplication *, NSData *data)
{
    registration = QString::fromLatin1(QByteArray(static_cast<const char *>(data.bytes), data.length).toHex());
}

void registrationFailed(id, SEL, UIApplication *, NSError *)
{
    registration.clear();
}
}

@interface DockpipeApprovalAlerts : NSObject <UNUserNotificationCenterDelegate>
@end

@implementation DockpipeApprovalAlerts
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
    didReceiveNotificationResponse:(UNNotificationResponse *)response
             withCompletionHandler:(void (^)(void))completion
{
    id hint = response.notification.request.content.userInfo[@"approval"];
    if ([response.actionIdentifier isEqualToString:UNNotificationDefaultActionIdentifier]
        && [hint isKindOfClass:NSString.class] && [hint length] == 64) {
        dispatch_async(dispatch_get_main_queue(), ^{
            reference = QString::fromNSString(hint);
        });
    }
    completion();
}
@end

void ApprovalAlerts::initialize()
{
    // Qt owns the application delegate. Only supply absent optional callbacks.
    Class delegate = [UIApplication.sharedApplication.delegate class];
    if (!delegate || UNUserNotificationCenter.currentNotificationCenter.delegate)
        return;

    SEL success = @selector(application:didRegisterForRemoteNotificationsWithDeviceToken:);
    SEL failure = @selector(application:didFailToRegisterForRemoteNotificationsWithError:);
    if ([delegate instancesRespondToSelector:success] || [delegate instancesRespondToSelector:failure])
        return;
    if (!class_addMethod(delegate, success, reinterpret_cast<IMP>(registered), "v@:@@")
        || !class_addMethod(delegate, failure, reinterpret_cast<IMP>(registrationFailed), "v@:@@"))
        return;

    static DockpipeApprovalAlerts *alerts = [DockpipeApprovalAlerts new];
    UNUserNotificationCenter.currentNotificationCenter.delegate = alerts;
}

void ApprovalAlerts::enable()
{
    auto center = UNUserNotificationCenter.currentNotificationCenter;
    if (![center.delegate isKindOfClass:DockpipeApprovalAlerts.class])
        return;
    [center requestAuthorizationWithOptions:UNAuthorizationOptionAlert | UNAuthorizationOptionSound
                          completionHandler:^(BOOL granted, NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (granted && !error)
                [UIApplication.sharedApplication registerForRemoteNotifications];
            else
                registration.clear();
        });
    }];
}

QString ApprovalAlerts::takeReference()
{
    const auto result = reference;
    reference.clear();
    return result;
}

QString ApprovalAlerts::token()
{
    return registration;
}
