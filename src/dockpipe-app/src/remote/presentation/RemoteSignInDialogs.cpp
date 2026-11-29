#include "RemoteSignInDialogs.h"

#include "HardwareKeyDialog.h"
#include "RemoteCommand.h"
#include "ResponsiveDialog.h"

#include <QApplication>
#include <QDesktopServices>
#include <QDialogButtonBox>
#include <QDir>
#include <QLabel>
#include <QPointer>
#include <QPushButton>
#include <QTemporaryFile>
#include <QUrlQuery>
#include <QVBoxLayout>
#include <QWebEngineDownloadRequest>
#include <QWebEnginePage>
#include <QWebEngineProfile>
#include <QWebEngineSettings>
#include <QWebEngineUrlRequestInfo>
#include <QWebEngineUrlRequestInterceptor>
#include <QWebEngineView>

namespace {

class BuiltinCallbackRequests final : public QWebEngineUrlRequestInterceptor {
public:
    BuiltinCallbackRequests(const QUrl &authorization, const QUrl &callback, QObject *parent)
        : QWebEngineUrlRequestInterceptor(parent), m_authorization(authorization), m_callback(callback),
          m_state(QUrlQuery(authorization).queryItemValue(QStringLiteral("state"), QUrl::FullyDecoded))
    {
    }

    void interceptRequest(QWebEngineUrlRequestInfo &request) override
    {
        if (request.resourceType() != QWebEngineUrlRequestInfo::ResourceTypeMainFrame ||
            request.requestMethod() != "GET") {
            request.block(true);
            return;
        }

        const QUrl url = request.requestUrl();
        if (url == m_authorization)
            return;

        const QUrlQuery query(url);
        const auto states = query.allQueryItemValues(QStringLiteral("state"), QUrl::FullyDecoded);
        const auto codes = query.allQueryItemValues(QStringLiteral("code"), QUrl::FullyDecoded);
        request.block(url.adjusted(QUrl::RemoveQuery) != m_callback ||
            query.queryItems().size() != 2 || states.size() != 1 || states.first() != m_state ||
            codes.size() != 1 || codes.first().isEmpty());
    }

private:
    const QUrl m_authorization;
    const QUrl m_callback;
    const QString m_state;
};

class BuiltinSignInView final : public QWebEngineView {
public:
    BuiltinSignInView(const QUrl &authorization, const QUrl &callback, QWidget *parent)
        : QWebEngineView(parent)
    {
        auto *profile = new QWebEngineProfile(this);
        profile->setHttpCacheType(QWebEngineProfile::NoCache);
        profile->setPersistentCookiesPolicy(QWebEngineProfile::NoPersistentCookies);
        profile->setUrlRequestInterceptor(new BuiltinCallbackRequests(authorization, callback, profile));
        connect(profile, &QWebEngineProfile::downloadRequested, this,
            [](QWebEngineDownloadRequest *download) { download->cancel(); });
        setPage(new QWebEnginePage(profile, this));
        settings()->setAttribute(QWebEngineSettings::JavascriptEnabled, false);
        setContextMenuPolicy(Qt::NoContextMenu);
    }

    ~BuiltinSignInView() override
    {
        delete page();
    }

protected:
    QWebEngineView *createWindow(QWebEnginePage::WebWindowType) override
    {
        return nullptr;
    }
};

class RemoteSignInDialogs final : public QObject {
    Q_DECLARE_TR_FUNCTIONS(RemoteSignInDialogs)

public:
    RemoteSignInDialogs(RemoteCommand &command, QWidget *parent)
        : QObject(&command), m_command(command), m_parent(parent)
    {
        connect(&command, &RemoteCommand::browserSignInRequested, this, &RemoteSignInDialogs::showBrowserPrompt);
        connect(&command, &RemoteCommand::builtinSignInRequested, this, &RemoteSignInDialogs::showBuiltinCallback);
        connect(&command, &RemoteCommand::busyChanged, this, [this](bool busy) {
            if (!busy)
                closeDialogs();
        });
    }

    void handleHardwareKey()
    {
        auto &command = m_command;
        connect(&command, &RemoteCommand::hardwareKeyPrompt, this, [this](const QJsonObject &prompt) {
            if (!m_hardware) {
                m_hardware = new HardwareKeyDialog(dialogParent());
                m_hardware->setAttribute(Qt::WA_DeleteOnClose);
                connect(m_hardware, &QDialog::rejected, &m_command, &RemoteCommand::cancel);
                connect(m_hardware, &HardwareKeyDialog::responseReady,
                        &m_command, &RemoteCommand::submitHardwareKeyResponse);
            }
            m_hardware->showPrompt(prompt);
            m_hardware->open();
        });
        connect(&command, &RemoteCommand::hardwareKeyStatus, this, [this](const QString &message) {
            if (m_hardware)
                m_hardware->showStatus(message);
        });
    }

    ~RemoteSignInDialogs() override
    {
        closeDialogs();
    }

private:
    QWidget *dialogParent() const
    {
        return m_parent ? m_parent.data() : QApplication::activeWindow();
    }

    dockpipe::ui::ResponsiveDialog *signInDialog()
    {
        if (m_hardware) {
            m_hardware->accept();
            m_hardware.clear();
        }

        auto *dialog = new dockpipe::ui::ResponsiveDialog(dialogParent());
        m_browser = dialog;
        dialog->setObjectName(QStringLiteral("remoteBrowserSignInDialog"));
        dialog->setWindowTitle(tr("Sign in to the network"));
        dialog->setAttribute(Qt::WA_DeleteOnClose);
        connect(dialog, &QDialog::rejected, &m_command, &RemoteCommand::cancel);
        return dialog;
    }

    void showBuiltinCallback(const QUrl &authorization, const QUrl &callback)
    {
        auto *dialog = signInDialog();
        dialog->setObjectName(QStringLiteral("remoteBuiltinSignInDialog"));
        auto *layout = new QVBoxLayout(dialog);
        auto *status = new QLabel(tr("Signing in with %1…").arg(callback.authority()), dialog);
        status->setTextFormat(Qt::PlainText);
        status->setWordWrap(true);
        layout->addWidget(status);
        auto *browser = new BuiltinSignInView(authorization, callback, dialog);
        browser->setObjectName(QStringLiteral("remoteBuiltinCallbackView"));
        layout->addWidget(browser, 1);

        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel, dialog);
        auto *fallback = buttons->addButton(tr("Open in system browser…"), QDialogButtonBox::ActionRole);
        fallback->hide();
        connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
        connect(fallback, &QPushButton::clicked, dialog, [this, dialog, authorization]() {
            dialog->accept();
            showBrowserPrompt(authorization);
        });
        const auto showFallback = [status, fallback] {
            status->setText(tr("Dockpipe couldn’t load the broker’s confirmation page."));
            fallback->show();
        };
        connect(browser, &QWebEngineView::loadFinished, dialog, [showFallback](bool succeeded) {
            if (!succeeded)
                showFallback();
        });
        connect(browser, &QWebEngineView::renderProcessTerminated, dialog, showFallback);
        layout->addWidget(buttons);
        dialog->setResponsiveLayout(QSize(490, 265), [buttons](bool compact) {
            for (auto *button : buttons->buttons())
                button->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        });
        dialog->open();
        browser->load(authorization);
    }

    void showBrowserPrompt(const QUrl &url)
    {
        auto *dialog = signInDialog();
        auto *layout = new QVBoxLayout(dialog);
        auto *instructions = new QLabel(tr("Continue in your browser to sign in with %1.").arg(url.host()), dialog);
        instructions->setObjectName(QStringLiteral("remoteBrowserSignInInstructions"));
        instructions->setTextFormat(Qt::PlainText);
        instructions->setWordWrap(true);
        layout->addWidget(instructions);

        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel, dialog);
        auto *openBrowser = buttons->addButton(tr("Continue in browser"), QDialogButtonBox::ActionRole);
        openBrowser->setObjectName(QStringLiteral("remoteBrowserSignInContinue"));
        openBrowser->setDefault(true);
        layout->addWidget(buttons);
        connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);

        connect(openBrowser, &QPushButton::clicked, dialog, [dialog, instructions, openBrowser, url]() {
            // The OS gets a local file URL. Keep the authorization URL out of
            // the browser launch arguments and remove the file with the prompt.
            auto *redirect = new QTemporaryFile(
                QDir::temp().filePath(QStringLiteral("dockpipe-sign-in-XXXXXX.html")), dialog);
            if (redirect->open() && redirect->setPermissions(QFileDevice::ReadOwner | QFileDevice::WriteOwner)) {
                const auto target = url.toString(QUrl::FullyEncoded).toHtmlEscaped().toUtf8();
                const QByteArray page = "<!doctype html><meta charset=\"utf-8\"><meta name=\"referrer\" content=\"no-referrer\">"
                    "<meta http-equiv=\"refresh\" content=\"0;url=" + target + "\">"
                    "<a rel=\"noreferrer\" href=\"" + target + "\">Continue signing in</a>";
                const bool written = redirect->write(page) == page.size() && redirect->flush();
                redirect->close();
                if (written && QDesktopServices::openUrl(QUrl::fromLocalFile(redirect->fileName()))) {
                    connect(dialog, &QDialog::finished, redirect, [redirect]() { redirect->remove(); });
                    instructions->setText(tr("Complete sign-in in your browser, then return to Dockpipe."));
                    openBrowser->setEnabled(false);
                    return;
                }
            }
            delete redirect;
            instructions->setText(tr("Dockpipe couldn’t open your browser. Try again or cancel."));
        });
        dialog->setResponsiveLayout(QSize(430, 155), [buttons](bool compact) {
            for (auto *button : buttons->buttons())
                button->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        });
        dialog->open();
    }

    void closeDialogs()
    {
        if (m_hardware)
            m_hardware->accept();
        if (m_browser)
            m_browser->accept();
        m_hardware.clear();
        m_browser.clear();
    }

    RemoteCommand &m_command;
    QPointer<QWidget> m_parent;
    QPointer<HardwareKeyDialog> m_hardware;
    QPointer<QDialog> m_browser;
};

}

void bindRemoteSignInDialogs(RemoteCommand &command, QWidget *parent)
{
    auto *dialogs = new RemoteSignInDialogs(command, parent);
    dialogs->handleHardwareKey();
}

void bindRemoteBrowserSignIn(RemoteCommand &command, QWidget *parent)
{
    new RemoteSignInDialogs(command, parent);
}
