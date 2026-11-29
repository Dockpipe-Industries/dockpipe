#include "MobileBrowserClient.h"
#include "MobileWebPlatform.h"
#include "dockpipe_mobile_transport.h"

#include <QJsonDocument>
#include <QJsonObject>
#include <QPointer>
#include <QtConcurrentRun>

MobileBrowserClient::MobileBrowserClient(QObject *parent) : QObject(parent)
{
    connect(&m_operation, &QFutureWatcher<QVariantMap>::finished, this, [this] {
        const auto request = m_request;
        auto result = m_operation.result();
        const auto route = result.take(QStringLiteral("route")).toMap();
        m_request = 0;
        m_busy = false;

        if (request != 0 && !route.isEmpty())
            showInteractiveRoute(request, route);
        else if (request != 0)
            emit completed(result);
        emit busyChanged();
    });

    m_routeCheck.setInterval(500);
    connect(&m_routeCheck, &QTimer::timeout, this, [this] {
        if (m_route == 0 || DockpipeMobileBrowserRouteActive(m_route))
            return;

        closeInteractiveRoute();
        emit completed({{QStringLiteral("message"), tr("Browser access ended. Refresh machines to reconnect.")}});
    });
}

MobileBrowserClient::~MobileBrowserClient()
{
    cancel();
    closeRendered();
}

void MobileBrowserClient::request(const QVariantMap &intent)
{
    if (m_busy)
        return;

    const bool interactive = intent.value(QStringLiteral("action")).toString() == QStringLiteral("interactive");
    if (interactive && !interactiveAvailable())
        return;

    m_interactiveAddress = interactive ? QUrl(intent.value(QStringLiteral("url")).toString(), QUrl::StrictMode) : QUrl();
    QByteArray request = QJsonDocument(QJsonObject::fromVariantMap(intent)).toJson(QJsonDocument::Compact);
    const auto id = DockpipeMobileBeginBrowser();
    m_request = id;
    m_busy = true;
    emit busyChanged();

    m_operation.setFuture(QtConcurrent::run([id, request = std::move(request)]() mutable {
        auto *reply = DockpipeMobileBrowser(id, request.data(), int(request.size()));
        request.fill('\0');

        const auto document = QJsonDocument::fromJson(QByteArray(reply));
        DockpipeMobileFree(reply);
        if (!document.isObject())
            return QVariantMap{{QStringLiteral("message"), tr("The browser returned an invalid response.")}};

        return document.object().toVariantMap();
    }));
}

void MobileBrowserClient::cancel()
{
    if (m_request != 0) {
        DockpipeMobileCancelBrowser(m_request);
        m_request = 0;
    }
    closeInteractiveRoute();
}

void MobileBrowserClient::closeRendered()
{
    DockpipeMobileCloseRenderedBrowser();
}

bool MobileBrowserClient::interactiveAvailable() const
{
#ifdef DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER
    return mobileWebViewAvailable();
#else
    return false;
#endif
}

void MobileBrowserClient::showInteractiveRoute(unsigned long long request, const QVariantMap &route)
{
#ifdef DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER
    const auto port = route.value(QStringLiteral("port")).toUInt();
    const auto password = route.value(QStringLiteral("password")).toString();
    if (port == 0 || port > 65535 || password.isEmpty() || !m_interactiveAddress.isValid()
        || !DockpipeMobileBrowserRouteActive(request)) {
        DockpipeMobileCancelBrowser(request);
        emit completed({{QStringLiteral("message"), tr("Could not open the authorized Browser connection.")}});
        return;
    }

    m_route = request;
    m_routeCheck.start();
    openMobileWebView(m_interactiveAddress, quint16(port), QStringLiteral("dockpipe"), password,
                      [client = QPointer<MobileBrowserClient>(this), request](QString message) {
        if (!client || client->m_route != request)
            return;

        client->m_route = 0;
        client->m_routeCheck.stop();
        DockpipeMobileCancelBrowser(request);
        client->completed({{QStringLiteral("message"), std::move(message)}});
    });
#else
    Q_UNUSED(route);
    DockpipeMobileCancelBrowser(request);
#endif
}

void MobileBrowserClient::closeInteractiveRoute()
{
    if (m_route == 0)
        return;

    const auto route = m_route;
    m_route = 0;
    m_routeCheck.stop();
    DockpipeMobileCancelBrowser(route);
#ifdef DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER
    closeMobileWebView();
#endif
}
