#include <QApplication>
#include <QHostAddress>
#include <QJsonDocument>
#include <QJsonObject>
#include <QProcess>
#include <QTemporaryDir>
#include <QTemporaryFile>
#include <QTcpServer>
#include <QTcpSocket>
#include <QTimer>
#include <QVBoxLayout>
#include <QWidget>
#include <QWindow>
#include <cstdio>
#include <memory>

namespace {
constexpr auto fixtureUrl = "http://remote-dns.invalid/dockpipe-installed-browser";
constexpr auto scriptUrl = "http://remote-dns.invalid/dockpipe-installed-browser-script";

void sendCommand(QProcess &launcher, const QJsonObject &command)
{
    launcher.write(QJsonDocument(command).toJson(QJsonDocument::Compact) + '\n');
}

void serveFixture(QTcpSocket *socket, const QByteArray &authorization, bool &scriptRan, QProcess &launcher)
{
    auto input = std::make_shared<QByteArray>();
    QObject::connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
    QObject::connect(socket, &QTcpSocket::readyRead, socket, [socket, input, authorization, &scriptRan, &launcher] {
        input->append(socket->read(16384));
        if (!input->contains("\r\n\r\n")) {
            if (input->size() >= 16384)
                socket->abort();
            return;
        }

        QByteArray response;
        QByteArray body;
        const bool authorized = input->contains(authorization);
        if (!authorized) {
            response = "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"dockpipe\"\r\n";
        } else if (input->startsWith(QByteArray("GET ") + fixtureUrl + ' ')) {
            response = "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\n";
            body = "<html><script>fetch('/dockpipe-installed-browser-script')</script></html>";
        } else if (input->startsWith(QByteArray("GET ") + scriptUrl + ' ')) {
            response = "HTTP/1.1 200 OK\r\n";
            scriptRan = true;
        } else {
            response = "HTTP/1.1 404 Not Found\r\n";
        }

        socket->write(response + "Connection: close\r\nContent-Length: "
            + QByteArray::number(body.size()) + "\r\n\r\n" + body);
        socket->disconnectFromHost();
        if (scriptRan)
            launcher.closeWriteChannel();
    });
}
}

int main(int argc, char **argv)
{
    QApplication application(argc, argv);
    if (argc != 2 || QGuiApplication::platformName() != QStringLiteral("xcb"))
        return 1;

    QTemporaryDir storage;
    QTemporaryFile request;
    QProcess launcher;
    QTcpServer proxy;
    if (!storage.isValid() || !request.open() || !proxy.listen(QHostAddress::LocalHost))
        return 2;

    // Disposable fixture credentials are accepted only by this loopback proxy.
    const QString password(64, QLatin1Char('a'));
    const auto config = QJsonDocument(QJsonObject{
        {"schema", "dockpipe.browser.host/v1"},
        {"endpoint", QStringLiteral("http://127.0.0.1:%1").arg(proxy.serverPort())},
        {"username", "dockpipe"},
        {"password", password},
        {"storage", storage.filePath(QStringLiteral("profile"))}
    }).toJson(QJsonDocument::Compact);
    if (request.write(config) != config.size() || !request.flush())
        return 2;

    bool scriptRan = false;
    const auto authorization = "\r\nProxy-Authorization: Basic "
        + (QByteArray("dockpipe:") + password.toLatin1()).toBase64() + "\r\n";
    QObject::connect(&proxy, &QTcpServer::newConnection, &application, [&] {
        while (auto *socket = proxy.nextPendingConnection())
            serveFixture(socket, authorization, scriptRan, launcher);
    });

    QWidget parent;
    QVBoxLayout layout(&parent);
    bool adopted = false;
    QObject::connect(&launcher, &QProcess::readyReadStandardOutput, &application, [&] {
        if (adopted || !launcher.canReadLine())
            return;

        const auto ready = QJsonDocument::fromJson(launcher.readLine()).object();
        const auto windowId = ready.value("window").toString().toULongLong();
        if (ready.value("type") != "ready" || ready.value("pid").toString().toLongLong() != launcher.processId() || !windowId) {
            application.exit(3);
            return;
        }

        auto *window = QWindow::fromWinId(WId(windowId));
        if (!window) {
            application.exit(3);
            return;
        }

        auto *container = QWidget::createWindowContainer(window, &parent);
        container->setAttribute(Qt::WA_NativeWindow);
        layout.addWidget(container);
        parent.resize(800, 600);
        parent.show();
        const auto parentId = container->winId();
        window->setParent(container->windowHandle());
        window->setGeometry(container->rect());
        QGuiApplication::sync();
        adopted = true;

        sendCommand(launcher, {{"type", "embedded"},
            {"parent", QString::number(quint64(parentId))},
            {"pid", QString::number(QCoreApplication::applicationPid())}});
        sendCommand(launcher, {{"type", "navigate"}, {"url", fixtureUrl}});
    });

    QObject::connect(&launcher, &QProcess::finished, &application, [&](int code, QProcess::ExitStatus status) {
        if (!scriptRan || status != QProcess::NormalExit || code != 0) {
            std::fprintf(stderr, "Installed remote Browser helper failed to complete the authenticated page check (exit %d)\n", code);
            application.exit(4);
            return;
        }

        std::puts("PASS: installed remote Browser rendered a page through the authenticated proxy and executed JavaScript");
        application.quit();
    });
    QObject::connect(&launcher, &QProcess::errorOccurred, &application, [&](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart)
            application.exit(5);
    });
    QTimer::singleShot(30000, &application, [&]() {
        std::fputs("Installed remote Browser smoke test timed out\n", stderr);
        application.exit(6);
    });

    launcher.start(QString::fromLocal8Bit(argv[1]), {"--browser-network-host", "--request", request.fileName()});
    const auto result = application.exec();
    if (launcher.state() != QProcess::NotRunning) {
        launcher.kill();
        launcher.waitForFinished(5000);
    }
    return result;
}
