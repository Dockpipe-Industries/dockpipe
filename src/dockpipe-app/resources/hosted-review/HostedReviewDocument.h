#pragma once

#include <QCoreApplication>
#include <QCryptographicHash>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLocale>
#include <QString>

namespace dockpipe::review {

inline QJsonObject viewerLanguage(const QLocale &locale, bool rightToLeft)
{
    const QJsonObject labels{
        {QStringLiteral("pageTitle"), QCoreApplication::translate("HostedReview", "Dockpipe · Review")},
        {QStringLiteral("overview"), QCoreApplication::translate("HostedReview", "Overview")},
        {QStringLiteral("changes"), QCoreApplication::translate("HostedReview", "Changes")},
        {QStringLiteral("reviewView"), QCoreApplication::translate("HostedReview", "Review view")},
        {QStringLiteral("description"), QCoreApplication::translate("HostedReview", "Description")},
        {QStringLiteral("activity"), QCoreApplication::translate("HostedReview", "Activity")},
        {QStringLiteral("filterAuthors"), QCoreApplication::translate("HostedReview", "Filter activity by author")},
        {QStringLiteral("details"), QCoreApplication::translate("HostedReview", "Review details")},
        {QStringLiteral("files"), QCoreApplication::translate("HostedReview", "Files")},
        {QStringLiteral("changedFiles"), QCoreApplication::translate("HostedReview", "Changed files")},
        {QStringLiteral("fileDiff"), QCoreApplication::translate("HostedReview", "File diff")},
        {QStringLiteral("completedTask"), QCoreApplication::translate("HostedReview", "Completed task")},
        {QStringLiteral("pendingTask"), QCoreApplication::translate("HostedReview", "Pending task")},
        {QStringLiteral("loadImages"), QCoreApplication::translate("HostedReview", "Load embedded images")},
        {QStringLiteral("unknownAuthor"), QCoreApplication::translate("HostedReview", "Unknown author")},
        {QStringLiteral("bot"), QCoreApplication::translate("HostedReview", "Bot")},
        {QStringLiteral("openThread"), QCoreApplication::translate("HostedReview", "Open thread ↗")},
        {QStringLiteral("openReview"), QCoreApplication::translate("HostedReview", "Open review ↗")},
        {QStringLiteral("reviewThread"), QCoreApplication::translate("HostedReview", "Review thread · %1")},
        {QStringLiteral("noTextDiff"), QCoreApplication::translate("HostedReview", "No text diff is available. Open the review on %1 to see the file.")},
        {QStringLiteral("outsideDiff"), QCoreApplication::translate("HostedReview", "Threads outside this diff")},
        {QStringLiteral("originalLine"), QCoreApplication::translate("HostedReview", "Original line %1 · %2")},
        {QStringLiteral("noChangedFiles"), QCoreApplication::translate("HostedReview", "No changed files were returned.")},
        {QStringLiteral("otherThreads"), QCoreApplication::translate("HostedReview", "Review threads on other files")},
        {QStringLiteral("fileUnavailable"), QCoreApplication::translate("HostedReview", "File unavailable")},
        {QStringLiteral("merged"), QCoreApplication::translate("HostedReview", "Merged")},
        {QStringLiteral("draft"), QCoreApplication::translate("HostedReview", "Draft")},
        {QStringLiteral("open"), QCoreApplication::translate("HostedReview", "Open")},
        {QStringLiteral("closed"), QCoreApplication::translate("HostedReview", "Closed")},
        {QStringLiteral("unknown"), QCoreApplication::translate("HostedReview", "Unknown")},
        {QStringLiteral("noDescription"), QCoreApplication::translate("HostedReview", "No description provided.")},
        {QStringLiteral("allAuthors"), QCoreApplication::translate("HostedReview", "All authors")},
        {QStringLiteral("noActivity"), QCoreApplication::translate("HostedReview", "No activity to show.")},
        {QStringLiteral("remainingComments"), QCoreApplication::translate("HostedReview", "See remaining comments on %1 ↗")},
        {QStringLiteral("requestedReviewers"), QCoreApplication::translate("HostedReview", "Requested reviewers")},
        {QStringLiteral("noneReported"), QCoreApplication::translate("HostedReview", "None reported")},
        {QStringLiteral("provider"), QCoreApplication::translate("HostedReview", "the provider")},
        {QStringLiteral("unverifiedDiff"), QCoreApplication::translate("HostedReview", "The file changes could not be verified against this review revision. Review threads appear separately from the diff.")},
        {QStringLiteral("partialReview"), QCoreApplication::translate("HostedReview", "Showing part of the review. Open it on %1 for the full changes and activity.")},
        {QStringLiteral("reviewSummaries"), QCoreApplication::translate("HostedReview", "Review summaries")},
        {QStringLiteral("approved"), QCoreApplication::translate("HostedReview", "Approved")},
        {QStringLiteral("changesRequested"), QCoreApplication::translate("HostedReview", "Changes requested")},
        {QStringLiteral("commented"), QCoreApplication::translate("HostedReview", "Commented")},
        {QStringLiteral("dismissed"), QCoreApplication::translate("HostedReview", "Dismissed")},
        {QStringLiteral("submitted"), QCoreApplication::translate("HostedReview", "Review submitted")},
    };
    return {{"labels", labels}, {"locale", locale.bcp47Name()}, {"rtl", rightToLeft}};
}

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
