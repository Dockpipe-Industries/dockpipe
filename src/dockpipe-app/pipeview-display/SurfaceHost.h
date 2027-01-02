#pragma once
#include "NativeApplication.h"
#include <QDialog>
#include <optional>
#include "ProcessShutdown.h"

// The host presents a native surface and brokers one approved package launch at a time.
class SurfaceHost final : public QDialog {
public:
    // No value means unavailable. An empty list means the user declined.
    using Authorize = std::function<std::optional<QStringList>(const QString&)>;
    SurfaceHost(const dockpipe::native::Provider& provider,
        QWidget* parent,
        QString path,
        QString executable,
        QString directory,
        Authorize authorize);

    ~SurfaceHost() override;
    void start(const QStringList& arguments);

protected:
    void paintEvent(QPaintEvent*) override;
    void mouseMoveEvent(QMouseEvent*) override;
    void mousePressEvent(QMouseEvent*) override;
    void leaveEvent(QEvent*) override;
    void wheelEvent(QWheelEvent*) override;
    void keyPressEvent(QKeyEvent*) override;
    bool focusNextPrevChild(bool) override;

private:
    void dispatch();
    void collect();
    void finish(int code, QProcess::ExitStatus status);

    dockpipe::native::Provider provider;
    std::unique_ptr<dockpipe::native::Application> screen;
    QString program;
    Authorize authorize;
    QProcess *process = new QProcess(this);
    QByteArray output;
    bool overflow = false;
};
