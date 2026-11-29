#include "HostedReviewDialog.h"
#include "../../../resources/hosted-review/HostedReviewDocument.h"

#include "DockpipeChoices.h"
#include "RemoteCommand.h"

#include <QComboBox>
#include <QDesktopServices>
#include <QDialog>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QLabel>
#include <QPointer>
#include <QPushButton>
#include <QRegularExpression>
#include <QSpinBox>
#include <QTimer>
#include <QVBoxLayout>
#include <QWebEngineNewWindowRequest>
#include <QWebEnginePage>
#include <QWebEngineProfile>
#include <QWebEngineSettings>
#include <QWebEngineView>

namespace dockpipe::review {
namespace {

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
    QDialog dialog(parent);
    dialog.setObjectName(QStringLiteral("hostedReviewDialog"));
    dialog.setWindowTitle(QObject::tr("GitHub pull request"));
    dialog.resize(1080, 720);
    auto *layout = new QVBoxLayout(&dialog);

    auto *repository = new QComboBox;
    repository->setAccessibleName(QObject::tr("GitHub repository"));
    for (const auto &value : repositories) {
        const auto remote = value.toObject();
        if (remote.value("provider").toString() != QStringLiteral("github"))
            continue;

        const auto address = remote.value("web_url").toString();
        repository->addItem(QStringLiteral("%1 · %2").arg(remote.value("remote").toString(), QUrl(address).path().mid(1)), address);
    }
    auto *number = new QSpinBox;
    number->setRange(1, 2147483647);
    number->setAccessibleName(QObject::tr("Pull request number"));
    auto *controls = new QHBoxLayout;
    auto *open = new QPushButton(QObject::tr("Open pull request"));
    controls->addWidget(repository, 1);
    controls->addWidget(number);
    controls->addWidget(open);
    const auto clientID = qEnvironmentVariable("DOCKPIPE_GITHUB_APP_CLIENT_ID");
    auto *connectGitHub = new QPushButton(QObject::tr("Sign in and open"));
    connectGitHub->setVisible(!clientID.isEmpty());
    controls->addWidget(connectGitHub);
    layout->addLayout(controls);

    auto *message = new QLabel;
    message->setTextFormat(Qt::PlainText);
    message->setWordWrap(true);
    layout->addWidget(message);
    auto *verify = new QPushButton(QObject::tr("Open GitHub to enter the code"));
    verify->hide();
    layout->addWidget(verify);
    QObject::connect(verify, &QPushButton::clicked, &dialog, [] {
        QDesktopServices::openUrl(QUrl(QStringLiteral("https://github.com/login/device")));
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
    QObject::connect(page, &QWebEnginePage::newWindowRequested, view, [](QWebEngineNewWindowRequest &request) {
        const auto url = request.requestedUrl();
        if (request.isUserInitiated() && url.scheme() == QStringLiteral("https") && url.userInfo().isEmpty())
            QDesktopServices::openUrl(url);
    });
    layout->addWidget(view, 1);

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
        [&reviewOutput, message, verify](const QByteArray &line) {
            const auto event = QJsonDocument::fromJson(line).object();
            if (event.value("event").toString() == QStringLiteral("github-device-sign-in")) {
                const auto code = event.value("code").toString();
                static const QRegularExpression codeFormat(QStringLiteral("^[A-Z0-9]{4}-[A-Z0-9]{4}$"));
                if (event.value("url").toString() == QStringLiteral("https://github.com/login/device")
                    && codeFormat.match(code).hasMatch()) {
                    message->setText(QObject::tr("Enter %1 on GitHub to authorize this review.").arg(code));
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
    const auto loadReview = [&](bool signIn) {
        failure.clear();
        reviewOutput.clear();
        verify->hide();
        setControlsEnabled(false);
        if (view->isVisible())
            view->setEnabled(false);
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
                view->setEnabled(true);
                setControlsEnabled(true);
                message->setText(failure.trimmed().isEmpty() ? QObject::tr("Could not load the pull request.") : failure.trimmed());
                return;
            }

            const auto finishRendering = [view, message, setControlsEnabled](bool rendered) {
                view->setEnabled(true);
                setControlsEnabled(true);
                if (rendered) {
                    message->clear();
                } else {
                    view->hide();
                    message->setText(QObject::tr("The review viewer failed to load."));
                }
            };
            QObject::connect(view, &QWebEngineView::loadFinished, view, [view, review, finishRendering](bool loaded) {
                if (!loaded) {
                    finishRendering(false);
                    return;
                }

                const QPointer<QWebEngineView> guard(view);
                view->page()->runJavaScript(loadScript(review), [guard, finishRendering](const QVariant &result) {
                    const bool rendered = result.toBool();
                    QTimer::singleShot(0, [guard, finishRendering, rendered] {
                        if (guard)
                            finishRendering(rendered);
                    });
                });
            }, Qt::SingleShotConnection);
            message->setText(QObject::tr("Opening review…"));
            view->show();
            view->setHtml(html);
        }, signIn ? 930000 : 30000);
    };
    QObject::connect(open, &QPushButton::clicked, &dialog, [&] { loadReview(false); });
    QObject::connect(connectGitHub, &QPushButton::clicked, &dialog, [&] { loadReview(true); });
    dialog.exec();
    delete view;
}

}
