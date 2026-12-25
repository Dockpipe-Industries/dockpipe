#include "ApprovalAlerts.h"
#include <QGuiApplication>
#include <QQmlApplicationEngine>

#ifdef Q_OS_ANDROID
#include <QColor>
#include <QJniObject>

namespace {
void matchAndroidSystemBars(const QColor &background)
{
    using Android = QNativeInterface::QAndroidApplication;
    Android::runOnAndroidMainThread([color = jint(background.rgba())] {
        if (!Android::isActivityContext())
            return;

        const QJniObject activity = Android::context();
        const auto window = activity.callObjectMethod("getWindow", "()Landroid/view/Window;");
        if (!window.isValid())
            return;

        const auto backdrop = QJniObject("android/graphics/drawable/ColorDrawable", "(I)V", color);
        window.callMethod<void>("setBackgroundDrawable", "(Landroid/graphics/drawable/Drawable;)V", backdrop.object());

        if (Android::sdkVersion() >= 30) {
            const auto controller = window.callObjectMethod("getInsetsController", "()Landroid/view/WindowInsetsController;");
            if (controller.isValid()) {
                constexpr auto type = "android/view/WindowInsetsController";
                const jint lightStatus = QJniObject::getStaticField<jint>(type, "APPEARANCE_LIGHT_STATUS_BARS");
                const jint lightNavigation = QJniObject::getStaticField<jint>(type, "APPEARANCE_LIGHT_NAVIGATION_BARS");
                controller.callMethod<void>("setSystemBarsAppearance", "(II)V", 0, lightStatus | lightNavigation);
            }
        } else {
            const auto view = window.callObjectMethod("getDecorView", "()Landroid/view/View;");
            constexpr auto type = "android/view/View";
            const jint lightStatus = QJniObject::getStaticField<jint>(type, "SYSTEM_UI_FLAG_LIGHT_STATUS_BAR");
            const jint lightNavigation = QJniObject::getStaticField<jint>(type, "SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR");
            const auto flags = view.callMethod<jint>("getSystemUiVisibility");
            view.callMethod<void>("setSystemUiVisibility", "(I)V", flags & ~(lightStatus | lightNavigation));
        }

        if (Android::sdkVersion() < 35) {
            window.callMethod<void>("setStatusBarColor", "(I)V", color);
            window.callMethod<void>("setNavigationBarColor", "(I)V", color);
        }
    });
}
}
#endif

int main(int argc, char **argv)
{
    QGuiApplication app(argc, argv);
#ifdef DOCKPIPE_APPROVAL_ALERTS
    ApprovalAlerts::initialize();
#endif
    QCoreApplication::setApplicationName(QStringLiteral("Dockpipe"));
    QCoreApplication::setApplicationVersion(QStringLiteral(DOCKPIPE_MOBILE_BUILD_LABEL));
    QCoreApplication::setOrganizationName(QStringLiteral("Dockpipe"));
    QQmlApplicationEngine engine;
#ifdef DOCKPIPE_BIOMETRIC_CHECK
    engine.load(QUrl(QStringLiteral("qrc:/qt/qml/Dockpipe/Mobile/BindingCheck.qml")));
#else
    engine.load(QUrl(QStringLiteral("qrc:/qt/qml/Dockpipe/Mobile/Main.qml")));
#endif
    if (engine.rootObjects().isEmpty())
        return 1;

#ifdef Q_OS_ANDROID
    const auto background = engine.rootObjects().constFirst()->property("backgroundColor").value<QColor>();
    QObject::connect(&app, &QGuiApplication::applicationStateChanged, &app, [background](Qt::ApplicationState state) {
        if (state == Qt::ApplicationActive)
            matchAndroidSystemBars(background);
    });
    matchAndroidSystemBars(background);
#endif

    return app.exec();
}
