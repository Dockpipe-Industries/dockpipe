#pragma once

#include <QCryptographicHash>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>
#include <QString>

namespace dockpipe::review {

inline QByteArray asset(const char *path)
{
    QFile file(QString::fromLatin1(path));
    if (!file.open(QIODevice::ReadOnly))
        return {};

    return file.readAll();
}

inline QString document()
{
    auto script = asset(":/dockpipe/hosted-review/review.js");
    auto style = asset(":/dockpipe/hosted-review/review.css");
    auto page = asset(":/dockpipe/hosted-review/review.html");
    if (script.isEmpty() || style.isEmpty() || page.isEmpty())
        return {};

    // The HTML parser normalizes line endings before checking inline content against CSP.
    script.replace("\r\n", "\n").replace('\r', '\n');
    style.replace("\r\n", "\n").replace('\r', '\n');
    page.replace("{{SCRIPT_HASH}}", QCryptographicHash::hash(script, QCryptographicHash::Sha256).toBase64());
    page.replace("{{STYLE_HASH}}", QCryptographicHash::hash(style, QCryptographicHash::Sha256).toBase64());
    page.replace("{{STYLE}}", style);
    page.replace("{{SCRIPT}}", script);
    return QString::fromUtf8(page);
}

inline QString loadScript(const QJsonObject &review)
{
    const auto data = QJsonDocument(review).toJson(QJsonDocument::Compact).toBase64();
    return QStringLiteral("window.showDockpipeReview('%1');").arg(QString::fromLatin1(data));
}

}
