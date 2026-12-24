#include "ResourceViewClient.h"

#include "ApprovalAlerts.h"
#include "BindingBiometrics.h"

#include <QCryptographicHash>
#include <QUuid>
#include "dockpipe_mobile_transport.h"

#include <QDesktopServices>
#include <QJsonDocument>
#include <QJsonObject>
#include <QUrl>
#include <QtConcurrentRun>

#ifdef Q_OS_IOS
bool presentMobileHostedReview(const QJsonObject &review);
bool presentMobileHostedReviewVerification();
void dismissMobileHostedReviewPresentation();
#endif

namespace {

QVariantMap sessionBoundIntent(QVariantMap intent)
{
    const auto sessionGeneration = DockpipeMobileTerminalSession();
    intent.insert(QStringLiteral("session_generation"), QString::number(sessionGeneration));
    return intent;
}

using MobileRequest = char *(*)(char *, int);

QVariantMap invokeTransport(QByteArray request, MobileRequest invoke)
{
    auto *reply = invoke(request.data(), int(request.size()));
    request.fill('\0');
    const auto document = QJsonDocument::fromJson(QByteArray(reply));
    DockpipeMobileFree(reply);
    if (!document.isObject())
        return {{QStringLiteral("message"), ResourceViewClient::tr("The remote view returned an invalid response.")}};

    return document.object().toVariantMap();
}

#if defined(Q_OS_ANDROID) || defined(Q_OS_IOS)
QVariantMap biometricWorkflowRequest(QByteArray request)
{
    auto intent = QJsonDocument::fromJson(request).object();
    const auto action = intent.value(QStringLiteral("action")).toString();
#ifdef DOCKPIPE_BIOMETRIC_CHECK
    if (action == QStringLiteral("binding-check")) {
        auto key = bindingPublicKey();
        if (key.size() != 65)
            return {{QStringLiteral("message"), ResourceViewClient::tr("Hardware biometric key unavailable.")}};

        char *encoded = DockpipeMobileApprovalTestChallenge(key.data(), int(key.size()), 0, 0);
        if (!encoded)
            return {{QStringLiteral("message"), ResourceViewClient::tr("Could not prepare the offline check.")}};

        const auto message = QByteArray::fromBase64(QByteArray(encoded));
        DockpipeMobileFree(encoded);
        auto signature = signBindingApproval(message);
        const bool verified = DockpipeMobileApprovalTestVerify(signature.data(), int(signature.size()));
        return {{QStringLiteral("verified"), verified},
                {QStringLiteral("message"), verified ? ResourceViewClient::tr("Signature verified.")
                                                     : ResourceViewClient::tr("Cancelled or signature rejected.")}};
    }
#endif
    const bool enrollment = action == QStringLiteral("enroll-approver");
    if (!enrollment && action != QStringLiteral("binding-review") && action != QStringLiteral("binding-approve"))
        return invokeTransport(request, DockpipeMobileWorkflow);

    const auto publicKey = bindingPublicKey();
    QString fingerprint;
    if (publicKey.size() == 65 && publicKey.front() == 4)
        fingerprint = QString::fromLatin1(QCryptographicHash::hash(publicKey, QCryptographicHash::Sha256).toHex());

    if (action == QStringLiteral("binding-review")) {
        auto response = invokeTransport(request, DockpipeMobileWorkflow);
        response.insert(QStringLiteral("signingKey"), fingerprint);
        return response;
    }

    // Obtain the exact challenge from the authenticated session again. Never
    // use bytes or a signature passed from the presentation layer.
    if (fingerprint.isEmpty())
        return {{QStringLiteral("message"), ResourceViewClient::tr("A hardware biometric key is unavailable.")}};

    QJsonObject proof{{QStringLiteral("public_key"), QString::fromLatin1(publicKey.toBase64())}};
    intent.remove(QStringLiteral("proof"));
    if (enrollment) {
        intent.insert(QStringLiteral("action"), QStringLiteral("enrollment-begin"));
        intent.insert(QStringLiteral("proof"), proof);
    } else {
        intent.insert(QStringLiteral("action"), QStringLiteral("binding-challenge"));
    }
    const auto challengeReply = invokeTransport(QJsonDocument(intent).toJson(QJsonDocument::Compact),
                                                DockpipeMobileWorkflow);
    const auto challenge = QByteArray::fromBase64(challengeReply.value(QStringLiteral("challenge")).toByteArray());
    if (challenge.isEmpty() || (!enrollment && fingerprint != challengeReply.value(QStringLiteral("expected_key")).toString())) {
        return {{QStringLiteral("message"), ResourceViewClient::tr("Review the current request on the enrolled device.")}};
    }

    const auto signature = signBindingApproval(challenge, enrollment);
    if (signature.isEmpty())
        return {{QStringLiteral("message"), ResourceViewClient::tr("Biometric approval did not complete.")}};

    proof.insert(QStringLiteral("signature"), QString::fromLatin1(signature.toBase64()));
    intent.insert(QStringLiteral("action"), enrollment ? QStringLiteral("enrollment-finish")
                                                      : QStringLiteral("binding-approve"));
    intent.insert(QStringLiteral("proof"), proof);
    auto result = invokeTransport(QJsonDocument(intent).toJson(QJsonDocument::Compact), DockpipeMobileWorkflow);
    if (enrollment && result.value(QStringLiteral("message")).toString().isEmpty())
        result.insert(QStringLiteral("comparisonCode"), challengeReply.value(QStringLiteral("comparisonCode")));

    return result;
}
#endif

}

bool ResourceViewClient::presentHostedReview()
{
#ifdef Q_OS_IOS
    const auto review = m_result.value(QStringLiteral("hosted_review")).toMap();
    return presentMobileHostedReview(QJsonObject::fromVariantMap(review));
#else
    return false;
#endif
}

bool ResourceViewClient::openHostedReviewVerification()
{
#ifdef Q_OS_IOS
    return presentMobileHostedReviewVerification();
#else
    return QDesktopServices::openUrl(QUrl(QStringLiteral("https://github.com/login/device")));
#endif
}

void ResourceViewClient::dismissHostedReviewPresentation()
{
#ifdef Q_OS_IOS
    dismissMobileHostedReviewPresentation();
#endif
}

ResourceViewClient::ResourceViewClient(QObject *parent) : QObject(parent)
{
    connect(&m_operation, &QFutureWatcher<QVariantMap>::finished, this, [this] {
        m_busy = false;
        const auto publishedGeneration = m_requestedGeneration;
        const bool current = publishedGeneration == m_generation;
        if (current) {
            m_result = m_operation.result();
            if (m_result.value(QStringLiteral("truncated")).toBool()) {
                m_terminalDecoder.resetState();
                m_escape = Escape::None;
            }
            const QByteArray bytes = QByteArray::fromBase64(m_result.take(QStringLiteral("data")).toByteArray());
            if (!bytes.isEmpty())
                m_result.insert(QStringLiteral("terminalText"), terminalText(bytes));
        }

        emit changed();
        if (current && publishedGeneration == m_generation)
            emit completed();
    });
}

void ResourceViewClient::request(const QVariantMap &intent)
{
    if (!m_busy)
        start(sessionBoundIntent(intent), DockpipeMobileResource);
}

void ResourceViewClient::requestTerminal(const QVariantMap &intent)
{
    if (m_busy)
        return;

    auto ownedIntent = intent;
    if (intent.value(QStringLiteral("action")).toString() == QStringLiteral("open")) {
        const auto sessionGeneration = DockpipeMobileTerminalSession();
        ownedIntent.insert(QStringLiteral("session_generation"), QString::number(sessionGeneration));
        m_terminalOwner = QUuid::createUuid().toString(QUuid::WithoutBraces);
        m_terminalDecoder.resetState();
        m_escape = Escape::None;
    }
    ownedIntent.insert(QStringLiteral("owner"), m_terminalOwner);
    start(ownedIntent, DockpipeMobileTerminal);
}

void ResourceViewClient::requestApp(const QVariantMap &intent)
{
    if (!m_busy)
        start(sessionBoundIntent(intent), DockpipeMobileApp);
}

bool ResourceViewClient::alertsSupported() const
{
#ifdef DOCKPIPE_APPROVAL_ALERTS
    return true;
#else
    return false;
#endif
}

void ResourceViewClient::enableAlerts()
{
#ifdef DOCKPIPE_APPROVAL_ALERTS
    ApprovalAlerts::enable();
#endif
}

QString ResourceViewClient::takeAlert()
{
#ifdef DOCKPIPE_APPROVAL_ALERTS
    return ApprovalAlerts::takeReference();
#else
    return {};
#endif
}

bool ResourceViewClient::registerAlerts()
{
#ifdef DOCKPIPE_APPROVAL_ALERTS
    const auto token = ApprovalAlerts::token();
    if (m_busy || token.isEmpty())
        return false;

#ifdef Q_OS_IOS
    const auto provider = QStringLiteral("apns");
#else
    const auto provider = QStringLiteral("fcm");
#endif
    const QVariantMap registration{{"provider", provider}, {"token", token}};
    requestWorkflow({{"action", "approval-push"}, {"push", registration}});
    return true;
#else
    return false;
#endif
}

void ResourceViewClient::requestWorkflow(const QVariantMap &intent)
{
    if (!m_busy)
        start(sessionBoundIntent(intent), DockpipeMobileWorkflow);
}

void ResourceViewClient::start(const QVariantMap &intent, RequestFunction invoke)
{
    if (m_busy)
        return;

    QByteArray request = QJsonDocument(QJsonObject::fromVariantMap(intent)).toJson(QJsonDocument::Compact);
    m_requestedGeneration = ++m_generation;
    m_busy = true;
    m_result.clear();
    emit changed();

    m_operation.setFuture(QtConcurrent::run([request = std::move(request), invoke]() mutable {
#if defined(Q_OS_ANDROID) || defined(Q_OS_IOS)
        if (invoke == DockpipeMobileWorkflow)
            return biometricWorkflowRequest(std::move(request));
#endif
        return invokeTransport(std::move(request), invoke);
    }));
}

QString ResourceViewClient::terminalText(const QByteArray &bytes)
{
    const QString decoded = m_terminalDecoder.decode(bytes);
    QString text;
    text.reserve(decoded.size());

    for (const QChar character : decoded) {
        const ushort value = character.unicode();
        if (value == 0x18 || value == 0x1a) { // CAN or SUB cancels an escape or control string.
            m_escape = Escape::None;
            continue;
        }

        switch (m_escape) {
        case Escape::None:
            if (value == 0x1b)
                m_escape = Escape::Prefix;
            else if (value == '\n' || value == '\t' || (value >= 0x20 && (value < 0x7f || value >= 0xa0)))
                text.append(character);
            break;
        case Escape::Prefix:
            if (character == QLatin1Char('[')) {
                m_escape = Escape::Sequence;
            } else if (character == QLatin1Char(']') || character == QLatin1Char('P')
                       || character == QLatin1Char('_') || character == QLatin1Char('^') || character == QLatin1Char('X')) {
                m_terminalStringIsOsc = character == QLatin1Char(']');
                m_escape = Escape::String;
            } else if (value >= 0x20 && value <= 0x2f) {
                m_escape = Escape::Intermediate;
            } else {
                m_escape = Escape::None;
            }
            break;
        case Escape::Intermediate:
            if (value == 0x1b)
                m_escape = Escape::Prefix;
            else if (value < 0x20 || value > 0x2f)
                m_escape = Escape::None;
            break;
        case Escape::Sequence:
            if (value == 0x1b)
                m_escape = Escape::Prefix;
            else if (value >= 0x40 && value <= 0x7e)
                m_escape = Escape::None;
            break;
        case Escape::String:
            if (value == 0x07 && m_terminalStringIsOsc)
                m_escape = Escape::None;
            else if (value == 0x1b)
                m_escape = Escape::StringEnd;
            break;
        case Escape::StringEnd:
            m_escape = character == QLatin1Char('\\') ? Escape::None : Escape::String;
            break;
        }
    }

    return text;
}

void ResourceViewClient::reset()
{
    ++m_generation;
    m_result.clear();
    emit changed();
}
