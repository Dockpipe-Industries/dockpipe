#include <QCoreApplication>
#include <QFutureWatcher>
#include <QJniObject>
#include <QtConcurrentRun>

void scanDockpipePairingCode(std::function<void(QString, QString)> completion)
{
    auto *watcher = new QFutureWatcher<QString>(QCoreApplication::instance());
    QObject::connect(watcher, &QFutureWatcher<QString>::finished, watcher, [watcher, completion] {
        const auto link = watcher->result();
        watcher->deleteLater();
        if (link.isEmpty()) {
            completion({}, QCoreApplication::translate("NetworkClient", "Scan cancelled or unavailable. Try pasting the pairing link."));
            return;
        }

        completion(link, {});
    });

    watcher->setFuture(QtConcurrent::run([] {
        const auto activity = QNativeInterface::QAndroidApplication::context();
        const auto result = QJniObject::callStaticObjectMethod(
            "com/dockpipe/mobile/PairingScanner", "scan",
            "(Landroid/content/Context;)Ljava/lang/String;", activity.object());
        return result.toString();
    }));
}
