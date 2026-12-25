#include "BindingBiometrics.h"

#include <QCoreApplication>
#include <QJniObject>

namespace {
constexpr auto signerClass = "com/dockpipe/mobile/BindingBiometrics";
}

QByteArray bindingPublicKey()
{
    const auto result = QJniObject::callStaticObjectMethod(
        signerClass, "publicKey", "()Ljava/lang/String;");
    return QByteArray::fromBase64(result.toString().toLatin1());
}

QByteArray signBindingApproval(const QByteArray &challenge, bool enrollment)
{
    const auto activity = QNativeInterface::QAndroidApplication::context();
    const auto message = QJniObject::fromString(QString::fromLatin1(challenge.toBase64()));
    const auto result = QJniObject::callStaticObjectMethod(
        signerClass, "sign", "(Landroid/content/Context;Ljava/lang/String;Z)Ljava/lang/String;",
        activity.object(), message.object(), jboolean(enrollment));
    return QByteArray::fromBase64(result.toString().toLatin1());
}
