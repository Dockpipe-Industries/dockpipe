#include "MobileDesktopClient.h"
#include "dockpipe_mobile_transport.h"

#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QPainter>
#include <QtConcurrentRun>
#include <utility>

namespace {
QVariantMap requestDesktop(const QVariantMap &intent)
{
    QByteArray request = QJsonDocument(QJsonObject::fromVariantMap(intent)).toJson(QJsonDocument::Compact);
    auto *reply = DockpipeMobileDesktopRequest(request.data(), int(request.size()));
    const auto document = QJsonDocument::fromJson(QByteArray(reply));
    DockpipeMobileFree(reply);

    if (!document.isObject()) {
        return QVariantMap{{QStringLiteral("message"),
                            MobileDesktopClient::tr("The desktop viewer returned an invalid response.")}};
    }
    return document.object().toVariantMap();
}

QVariantMap sessionCommand(const QString &action, quint64 handle)
{
    return {{QStringLiteral("action"), action}, {QStringLiteral("handle"), handle}};
}

void releaseFrame(void *pixels)
{
    DockpipeMobileFree(static_cast<char *>(pixels));
}

QVariantMap keyEvent(int usage, bool down)
{
    return {{QStringLiteral("kind"), QStringLiteral("key")},
            {QStringLiteral("hid_usage"), usage}, {QStringLiteral("down"), down}};
}

void appendKeyStroke(QVariantList &events, int usage, const QList<int> &modifiers)
{
    for (const int modifier : modifiers)
        events.append(keyEvent(modifier, true));

    events.append(keyEvent(usage, true));
    events.append(keyEvent(usage, false));

    for (auto modifier = modifiers.crbegin(); modifier != modifiers.crend(); ++modifier)
        events.append(keyEvent(*modifier, false));
}

struct PrintableKey {
    int usage = 0;
    bool shift = false;
};

PrintableKey printableKey(QChar character)
{
    const auto code = character.unicode();
    if (code >= 'a' && code <= 'z')
        return {code - 'a' + 4, false};
    if (code >= 'A' && code <= 'Z')
        return {code - 'A' + 4, true};

    constexpr int usages[] = {30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 45,
                              46, 47, 48, 49, 51, 52, 53, 54, 55, 56};
    constexpr auto plain = QLatin1StringView("1234567890-=[]\\;'`,./");
    constexpr auto shifted = QLatin1StringView("!@#$%^&*()_+{}|:\"~<>?");
    if (const auto index = plain.indexOf(character); index >= 0)
        return {usages[index], false};
    if (const auto index = shifted.indexOf(character); index >= 0)
        return {usages[index], true};

    switch (code) {
    case ' ':
        return {44, false};
    case '\n':
    case '\r':
        return {40, false};
    case '\t':
        return {43, false};
    default:
        return {};
    }
}

int keyUsage(int key)
{
    if (key >= Qt::Key_F1 && key <= Qt::Key_F12)
        return key - Qt::Key_F1 + 58;
    if (key >= Qt::Key_Space && key <= Qt::Key_AsciiTilde)
        return printableKey(QChar(static_cast<char16_t>(key))).usage;

    switch (key) {
    case Qt::Key_Return:
    case Qt::Key_Enter: return 40;
    case Qt::Key_Escape: return 41;
    case Qt::Key_Backspace: return 42;
    case Qt::Key_Tab:
    case Qt::Key_Backtab: return 43;
    case Qt::Key_Insert: return 73;
    case Qt::Key_Home: return 74;
    case Qt::Key_PageUp: return 75;
    case Qt::Key_Delete: return 76;
    case Qt::Key_End: return 77;
    case Qt::Key_PageDown: return 78;
    case Qt::Key_Right: return 79;
    case Qt::Key_Left: return 80;
    case Qt::Key_Down: return 81;
    case Qt::Key_Up: return 82;
    default: return 0;
    }
}

QVariantMap pointerEvent(const QString &kind, QPointF point)
{
    return {{QStringLiteral("kind"), kind}, {QStringLiteral("x"), point.x()}, {QStringLiteral("y"), point.y()}};
}

QVariantMap mouseButton(QPointF point, int button, bool down)
{
    auto event = pointerEvent(QStringLiteral("button"), point);
    event.insert(QStringLiteral("button"), button);
    event.insert(QStringLiteral("down"), down);
    return event;
}
}

MobileDesktopClient::MobileDesktopClient(QQuickItem *parent) : QQuickPaintedItem(parent)
{
    setOpaquePainting(true);
    m_poll.setInterval(66);
    connect(&m_poll, &QTimer::timeout, this, &MobileDesktopClient::poll);

    connect(qGuiApp, &QGuiApplication::applicationStateChanged, this, [this](Qt::ApplicationState state) {
        if (state != Qt::ApplicationActive)
            disconnectDesktop();
    });
    connect(&m_catalogRequest, &QFutureWatcher<QVariantMap>::finished, this, [this] {
        m_loadingTargets = false;

        if (m_pageActive && m_requestedGeneration == m_catalogGeneration) {
            const auto reply = m_catalogRequest.result();
            m_targets = reply.value(QStringLiteral("targets")).toList();
            setStatus(reply);
        }
        if (m_refreshPending && m_pageActive) {
            m_refreshPending = false;
            loadTargets();
            return;
        }
        emit catalogChanged();
    });
}

MobileDesktopClient::~MobileDesktopClient()
{
    if (m_handle != 0)
        requestDesktop(sessionCommand(QStringLiteral("close"), m_handle));
}

void MobileDesktopClient::setPageActive(bool active)
{
    if (active == m_pageActive)
        return;

    m_pageActive = active;
    ++m_catalogGeneration;
    if (active) {
        loadTargets();
    } else {
        m_refreshPending = false;
        m_targets.clear();
        disconnectDesktop();
        emit catalogChanged();
    }
    emit pageActiveChanged();
}

void MobileDesktopClient::loadTargets()
{
    if (!m_pageActive)
        return;
    if (m_loadingTargets || m_handle != 0) {
        m_refreshPending = true;
        return;
    }

    m_requestedGeneration = m_catalogGeneration;
    m_loadingTargets = true;
    m_targets.clear();
    setStatus({});
    emit catalogChanged();
    m_catalogRequest.setFuture(QtConcurrent::run([] {
        return requestDesktop({{QStringLiteral("action"), QStringLiteral("list")}});
    }));
}

void MobileDesktopClient::openDesktop(const QVariantMap &target, bool control)
{
    if (!m_pageActive || m_loadingTargets || m_handle != 0 || !m_targets.contains(target)
        || QGuiApplication::applicationState() != Qt::ApplicationActive) {
        return;
    }

    m_sequence = 0;
    resetView();
    const auto response = requestDesktop({{QStringLiteral("action"), QStringLiteral("open")},
                                          {QStringLiteral("target"), target}, {QStringLiteral("control"), control}});
    m_handle = response.value(QStringLiteral("handle")).toULongLong();
    setStatus(response);
    if (m_handle != 0)
        m_poll.start();
}

bool MobileDesktopClient::sendInput(const QVariantList &events)
{
    if (!m_control || m_handle == 0 || !m_pageActive
        || QGuiApplication::applicationState() != Qt::ApplicationActive)
        return false;

    auto intent = sessionCommand(QStringLiteral("input"), m_handle);
    intent.insert(QStringLiteral("events"), events);
    const auto reply = requestDesktop(intent);
    if (reply.value(QStringLiteral("state")).toString() != QStringLiteral("running")) {
        setStatus(reply);
        return false;
    }
    return reply.value(QStringLiteral("control")).toBool()
        && reply.value(QStringLiteral("message")).toString().isEmpty();
}

bool MobileDesktopClient::containsFramePoint(qreal x, qreal y) const
{
    const QMutexLocker lock(&m_frameLock);
    return !m_frame.isNull() && boundingRect().contains(x, y) && frameRect(m_frame.size()).contains(x, y);
}

QPointF MobileDesktopClient::normalizedPoint(qreal x, qreal y) const
{
    const QMutexLocker lock(&m_frameLock);
    if (m_frame.isNull() || width() <= 0 || height() <= 0)
        return {};

    const QRectF rect = frameRect(m_frame.size());
    return {qBound(0.0, (x - rect.left()) / rect.width(), 1.0),
            qBound(0.0, (y - rect.top()) / rect.height(), 1.0)};
}

void MobileDesktopClient::clickAt(qreal x, qreal y, int button)
{
    if (!containsFramePoint(x, y) || button < 0 || button > 1)
        return;

    const QPointF point = normalizedPoint(x, y);
    sendInput({mouseButton(point, button, true), mouseButton(point, button, false)});
}

void MobileDesktopClient::buttonAt(qreal x, qreal y, bool down)
{
    sendInput({mouseButton(normalizedPoint(x, y), 0, down)});
}

void MobileDesktopClient::moveAt(qreal x, qreal y)
{
    sendInput({pointerEvent(QStringLiteral("move"), normalizedPoint(x, y))});
}

void MobileDesktopClient::scrollAt(qreal x, qreal y, int horizontal, int vertical)
{
    auto event = pointerEvent(QStringLiteral("scroll"), normalizedPoint(x, y));
    event.insert(QStringLiteral("scroll_x"), qBound(-32768, horizontal, 32767));
    event.insert(QStringLiteral("scroll_y"), qBound(-32768, vertical, 32767));
    sendInput({event});
}

bool MobileDesktopClient::typeText(const QString &text)
{
    constexpr int batchLimit = 32;
    QVariantList events;
    for (const QChar character : text) {
        const auto stroke = printableKey(character);
        const int count = stroke.shift ? 4 : 2;
        if (stroke.usage == 0 || events.size() + count > batchLimit)
            return false;

        appendKeyStroke(events, stroke.usage, stroke.shift ? QList<int>{225} : QList<int>{});
    }
    return events.isEmpty() || sendInput(events);
}

bool MobileDesktopClient::pressKey(int qtKey, int modifiers)
{
    const int usage = keyUsage(qtKey);
    if (usage == 0)
        return false;

    QList<int> held;
    if (modifiers & Qt::ControlModifier)
        held.append(224);
    if (modifiers & Qt::ShiftModifier || qtKey == Qt::Key_Backtab)
        held.append(225);
    if (modifiers & Qt::AltModifier)
        held.append(226);
    if (modifiers & Qt::MetaModifier)
        held.append(227);

    QVariantList events;
    appendKeyStroke(events, usage, held);
    return sendInput(events);
}

void MobileDesktopClient::releaseInput()
{
    if (m_handle != 0 && m_control)
        requestDesktop(sessionCommand(QStringLiteral("release_input"), m_handle));
}

void MobileDesktopClient::disconnectDesktop()
{
    clearFrame();
    if (m_handle != 0)
        setStatus(requestDesktop(sessionCommand(QStringLiteral("close"), m_handle)));
}

void MobileDesktopClient::poll()
{
    const auto response = requestDesktop(sessionCommand(QStringLiteral("status"), m_handle));
    setStatus(response);
    if (m_state == QStringLiteral("closing") || m_state == QStringLiteral("closed") || m_state.isEmpty()) {
        clearFrame();
        if (m_state != QStringLiteral("closing")) {
            m_poll.stop();
            m_handle = 0;
            if (std::exchange(m_refreshPending, false) && m_pageActive)
                loadTargets();
        }
        return;
    }
    if (!m_pageActive || m_state != QStringLiteral("running"))
        return;

    uint64_t sequence = 0;
    int width = 0;
    int height = 0;
    auto *pixels = static_cast<uchar *>(DockpipeMobileDesktopFrame(m_handle, m_sequence, &sequence, &width, &height));
    if (!pixels)
        return;
    if (width < 2 || width > 960 || height < 2 || height > 540 || sequence <= m_sequence) {
        releaseFrame(pixels);
        disconnectDesktop();
        return;
    }

    const QImage image(static_cast<const uchar *>(pixels), width, height, width * 4,
                       QImage::Format_RGBX8888, releaseFrame, pixels);
    bool wasEmpty;
    {
        const QMutexLocker lock(&m_frameLock);
        wasEmpty = m_frame.isNull();
        const bool sizeChanged = m_frame.size() != image.size();
        m_frame = image;
        if (sizeChanged)
            clampPan(image.size());
    }
    m_sequence = sequence;
    update();
    if (wasEmpty)
        emit frameChanged();
}

void MobileDesktopClient::setStatus(const QVariantMap &reply)
{
    const QString state = reply.value(QStringLiteral("state")).toString();
    const QString message = reply.value(QStringLiteral("message")).toString();
    const bool control = reply.value(QStringLiteral("control")).toBool();
    if (m_state == state && m_message == message && m_control == control)
        return;

    m_state = state;
    m_message = message;
    m_control = control;
    emit sessionChanged();
}

bool MobileDesktopClient::frameAvailable() const
{
    const QMutexLocker lock(&m_frameLock);
    return !m_frame.isNull();
}

void MobileDesktopClient::clearFrame()
{
    {
        const QMutexLocker lock(&m_frameLock);
        if (m_frame.isNull())
            return;
        m_frame = {};
    }
    update();
    emit frameChanged();
}

void MobileDesktopClient::paint(QPainter *painter)
{
    painter->fillRect(boundingRect(), QColor("#0e1217"));

    QImage image;
    QRectF destination;
    {
        const QMutexLocker lock(&m_frameLock);
        image = m_frame;
        if (!image.isNull())
            destination = frameRect(image.size());
    }
    if (image.isNull())
        return;

    painter->setRenderHint(QPainter::SmoothPixmapTransform);
    painter->drawImage(destination, image);
}

QRectF MobileDesktopClient::frameRect(const QSize &size) const
{
    const QSizeF fitted = QSizeF(size).scaled(boundingRect().size(), Qt::KeepAspectRatio) * m_zoom;
    const QPointF topLeft((width() - fitted.width()) / 2, (height() - fitted.height()) / 2);
    return QRectF(topLeft + m_pan, fitted);
}

void MobileDesktopClient::clampPan(const QSize &size)
{
    const QSizeF fitted = frameRect(size).size();
    const qreal horizontal = qMax(0.0, (fitted.width() - width()) / 2);
    const qreal vertical = qMax(0.0, (fitted.height() - height()) / 2);
    m_pan.setX(qBound(-horizontal, m_pan.x(), horizontal));
    m_pan.setY(qBound(-vertical, m_pan.y(), vertical));
}

void MobileDesktopClient::transformView(qreal factor, QPointF anchor, QPointF translation)
{
    {
        const QMutexLocker lock(&m_frameLock);
        if (m_frame.isNull() || !qIsFinite(factor) || factor <= 0)
            return;

        const qreal zoom = qBound(1.0, m_zoom * factor, 4.0);
        const QPointF center(width() / 2, height() / 2);
        m_pan = anchor - center + (center + m_pan - anchor) * (zoom / m_zoom) + translation;
        m_zoom = zoom;
        clampPan(m_frame.size());
    }
    update();
}

void MobileDesktopClient::resetView()
{
    {
        const QMutexLocker lock(&m_frameLock);
        m_zoom = 1;
        m_pan = {};
    }
    update();
}

void MobileDesktopClient::geometryChange(const QRectF &newGeometry, const QRectF &oldGeometry)
{
    QQuickPaintedItem::geometryChange(newGeometry, oldGeometry);
    const QMutexLocker lock(&m_frameLock);
    if (!m_frame.isNull())
        clampPan(m_frame.size());
}
