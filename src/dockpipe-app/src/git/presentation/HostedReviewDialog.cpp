#include "HostedReviewDialog.h"
#include "../../../resources/hosted-review/HostedReviewDocument.h"

#include "DockpipeChoices.h"
#include "LauncherTranslations.h"
#include "RemoteCommand.h"
#include "ResponsiveDialog.h"

#include <QApplication>
#include <QComboBox>
#include <QDesktopServices>
#include <QGridLayout>
#include <QJsonDocument>
#include <QJsonArray>
#include <QLabel>
#include <QLocale>
#include <QMessageBox>
#include <QPointer>
#include <QPushButton>
#include <QRegularExpression>
#include <QSpinBox>
#include <QTimer>
#include <QVBoxLayout>
#include <QWebEngineLoadingInfo>
#include <QWebEngineNewWindowRequest>
#include <QWebEnginePage>
#include <QWebEngineProfile>
#include <QWebEngineSettings>
#include <QWebEngineView>

namespace dockpipe::review {
namespace {

QJsonObject viewerLanguage()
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
    const auto language = LauncherTranslations::activeLanguage();
    return {{"labels", labels}, {"locale", QLocale(language).bcp47Name()},
        {"rtl", QApplication::layoutDirection() == Qt::RightToLeft}};
}

class ReviewPage final : public QWebEnginePage {
public:
    ReviewPage(QWebEngineProfile *profile, QObject *parent) : QWebEnginePage(profile, parent) {}

protected:
    bool acceptNavigationRequest(const QUrl &url, NavigationType, bool mainFrame) override
    {
        return mainFrame && url.scheme() == QStringLiteral("data");
    }
};

}

void openDesktopReview(QWidget *parent, const QJsonArray &repositories)
{
    dockpipe::ui::ResponsiveDialog dialog(parent);
    dialog.setObjectName(QStringLiteral("hostedReviewDialog"));
    dialog.setWindowTitle(QObject::tr("GitHub pull request"));
    auto *layout = new QVBoxLayout(&dialog);

    auto *repository = new QComboBox(&dialog);
    repository->setAccessibleName(QObject::tr("GitHub repository"));
    repository->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
    for (const auto &value : repositories) {
        const auto remote = value.toObject();
        if (remote.value("provider").toString() != QStringLiteral("github"))
            continue;

        const auto address = remote.value("web_url").toString();
        repository->addItem(QStringLiteral("%1 · %2").arg(remote.value("remote").toString(), QUrl(address).path().mid(1)), address);
    }
    auto *number = new QSpinBox(&dialog);
    number->setRange(1, 2147483647);
    number->setAccessibleName(QObject::tr("Pull request number"));
    auto *controls = new QGridLayout;
    auto *open = new QPushButton(QObject::tr("Open pull request"), &dialog);
    const auto clientID = qEnvironmentVariable("DOCKPIPE_GITHUB_APP_CLIENT_ID");
    auto *connectGitHub = new QPushButton(QObject::tr("Sign in and open"), &dialog);
    connectGitHub->setVisible(!clientID.isEmpty());
    layout->addLayout(controls);

    auto *message = new QLabel(&dialog);
    message->setTextFormat(Qt::PlainText);
    message->setTextInteractionFlags(Qt::TextSelectableByMouse | Qt::TextSelectableByKeyboard);
    message->setWordWrap(true);
    layout->addWidget(message);
    auto *verify = new QPushButton(QObject::tr("Open GitHub to enter the code"), &dialog);
    verify->hide();
    layout->addWidget(verify);
    const auto verificationAddress = QStringLiteral("https://github.com/login/device");
    QObject::connect(verify, &QPushButton::clicked, &dialog, [verificationAddress] {
        QDesktopServices::openUrl(QUrl(verificationAddress));
    });
    auto *view = new QWebEngineView(&dialog);
    // Keep the modal window in place when Chromium attaches its native child.
    view->setAttribute(Qt::WA_DontCreateNativeAncestors);
    view->setAttribute(Qt::WA_NativeWindow);
    view->setVisible(false);
    auto *profile = new QWebEngineProfile(&dialog);
    profile->setHttpCacheType(QWebEngineProfile::MemoryHttpCache);
    auto *page = new ReviewPage(profile, view);
    view->setPage(page);
    view->settings()->setAttribute(QWebEngineSettings::JavascriptCanOpenWindows, false);
    view->settings()->setAttribute(QWebEngineSettings::LocalContentCanAccessFileUrls, false);
    view->settings()->setAttribute(QWebEngineSettings::LocalContentCanAccessRemoteUrls, true);
    QObject::connect(page, &QWebEnginePage::newWindowRequested, view, [view](QWebEngineNewWindowRequest &request) {
        const auto url = request.requestedUrl();
        if (!request.isUserInitiated() || url.scheme() != QStringLiteral("https")
            || !url.userInfo().isEmpty() || url.host().isEmpty())
            return;

        if (url.host() != QStringLiteral("github.com") || url.port(443) != 443) {
            QMessageBox confirm(QMessageBox::Question, QObject::tr("Open external link"),
                QObject::tr("Open %1 in your default browser?").arg(url.authority()),
                QMessageBox::Yes | QMessageBox::Cancel, view);
            confirm.setTextFormat(Qt::PlainText);
            confirm.setDefaultButton(QMessageBox::Cancel);
            if (confirm.exec() != QMessageBox::Yes)
                return;
        }

        QDesktopServices::openUrl(url);
    });
    view->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Expanding);
    layout->addWidget(view, 1);
    dialog.setResponsiveLayout(QSize(1080, 720), [=](bool compact) {
        for (auto *control : {static_cast<QWidget *>(repository), static_cast<QWidget *>(number),
                              static_cast<QWidget *>(open), static_cast<QWidget *>(connectGitHub)}) {
            controls->removeWidget(control);
            control->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        }
        verify->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        controls->setColumnStretch(0, 1);
        controls->addWidget(repository, 0, 0);
        controls->addWidget(number, 0, 1);
        if (compact) {
            controls->addWidget(open, 1, 0, 1, 2);
            controls->addWidget(connectGitHub, 2, 0, 1, 2);
        } else {
            controls->addWidget(open, 0, 2);
            controls->addWidget(connectGitHub, 0, 3);
        }
    });

    const auto html = document();
    QString selectionError;
    const auto binary = DockpipeChoices::operatorDockpipeBinary(&selectionError);
    if (repository->count() == 0 || binary.isEmpty() || html.isEmpty()) {
        open->setEnabled(false);
        connectGitHub->setEnabled(false);
        message->setText(repository->count() == 0 ? QObject::tr("This workspace has no recognized GitHub remote.")
            : binary.isEmpty() ? selectionError : QObject::tr("The review viewer is unavailable."));
    }

    RemoteCommand command(&dialog);
    QString failure;
    QObject::connect(&command, &RemoteCommand::output, &dialog, [&failure](const QString &text) {
        if (!text.trimmed().startsWith(QLatin1Char('{')) && failure.size() < 1024)
            failure += text.left(1024 - failure.size());
    });
    QByteArray reviewOutput;
    QObject::connect(&command, &RemoteCommand::standardOutput, &dialog,
        [&reviewOutput, message, verify, verificationAddress](const QByteArray &line) {
            const auto event = QJsonDocument::fromJson(line).object();
            if (event.value("event").toString() == QStringLiteral("github-device-sign-in")) {
                const auto code = event.value("code").toString();
                static const QRegularExpression codeFormat(QStringLiteral("^[A-Z0-9]{4}-[A-Z0-9]{4}$"));
                if (event.value("url").toString() == verificationAddress && codeFormat.match(code).hasMatch()) {
                    message->setText(QObject::tr("Enter %1 at %2 to authorize this review.").arg(code, verificationAddress));
                    verify->show();
                }
            } else {
                reviewOutput += line;
            }
        });
    const auto setControlsEnabled = [open, connectGitHub, repository, number](bool enabled) {
        open->setEnabled(enabled);
        connectGitHub->setEnabled(enabled);
        repository->setEnabled(enabled);
        number->setEnabled(enabled);
    };
    QJsonObject loadedReview;
    quint64 renderGeneration = 0;
    const auto finishRendering = [view, message, setControlsEnabled](bool rendered) {
        setControlsEnabled(true);
        if (rendered) {
            view->show();
            message->clear();
        } else {
            view->hide();
            message->setText(QObject::tr("The review viewer failed to load."));
        }
    };
    QObject::connect(page, &QWebEnginePage::loadingChanged, &dialog, [&](const QWebEngineLoadingInfo &load) {
        if (loadedReview.isEmpty() || load.url().scheme() != QStringLiteral("data"))
            return;

        if (load.status() == QWebEngineLoadingInfo::LoadStartedStatus) {
            ++renderGeneration;
            setControlsEnabled(false);
            view->hide();
            message->setText(QObject::tr("Opening review…"));
            return;
        }
        if (load.status() != QWebEngineLoadingInfo::LoadSucceededStatus) {
            finishRendering(false);
            return;
        }

        const auto generation = renderGeneration;
        const QPointer<QWebEngineView> guard(view);
        view->page()->runJavaScript(loadScript(loadedReview), [guard, generation, &renderGeneration, finishRendering](const QVariant &result) {
            if (!guard)
                return;
            const bool rendered = result.toBool();
            QTimer::singleShot(0, guard.data(), [generation, &renderGeneration, finishRendering, rendered] {
                if (generation == renderGeneration)
                    finishRendering(rendered);
            });
        });
    });

    const auto loadReview = [&](bool signIn) {
        ++renderGeneration;
        loadedReview = {};
        failure.clear();
        reviewOutput.clear();
        verify->hide();
        setControlsEnabled(false);
        view->hide();
        message->setText(signIn ? QObject::tr("Starting GitHub sign-in…")
                                : QObject::tr("Loading pull request…"));
        QStringList arguments{QStringLiteral("git"),
                              signIn ? QStringLiteral("--github-device-review") : QStringLiteral("--hosted-review"),
                              repository->currentData().toString(), QString::number(number->value())};
        if (signIn)
            arguments.append(clientID);
        command.run(binary, arguments, [&](bool ok, const QByteArray &) {
            verify->hide();
            const auto review = QJsonDocument::fromJson(reviewOutput).object();
            if (!ok || !review.value("pull_request").isObject()) {
                setControlsEnabled(true);
                message->setText(failure.trimmed().isEmpty() ? QObject::tr("Could not load the pull request.") : failure.trimmed());
                return;
            }

            loadedReview = review;
            loadedReview.insert("ui", viewerLanguage());
            message->setText(QObject::tr("Opening review…"));
            view->setHtml(html);
        }, signIn ? 930000 : 30000);
    };
    QObject::connect(open, &QPushButton::clicked, &dialog, [&] { loadReview(false); });
    QObject::connect(connectGitHub, &QPushButton::clicked, &dialog, [&] { loadReview(true); });
    dialog.exec();
    delete view;
}

}
