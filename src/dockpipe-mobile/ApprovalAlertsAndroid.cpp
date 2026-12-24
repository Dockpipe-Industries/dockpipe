#include "ApprovalAlerts.h"

#include <QCoreApplication>
#include <QJniObject>

namespace {
constexpr auto activityClass = "com/dockpipe/mobile/ApprovalActivity";
}

void ApprovalAlerts::initialize()
{
    // Android delivers launch intents to the activity before Qt starts.
}

void ApprovalAlerts::enable()
{
    const QJniObject activity = QNativeInterface::QAndroidApplication::context();
    activity.callMethod<void>("enableNotifications");
}

QString ApprovalAlerts::takeReference()
{
    return QJniObject::callStaticObjectMethod(activityClass, "takeReference", "()Ljava/lang/String;").toString();
}

QString ApprovalAlerts::token()
{
    return QJniObject::callStaticObjectMethod(activityClass, "token", "()Ljava/lang/String;").toString();
}
