#pragma once
#include "NativeApplication.h"
#include <QDialog>
#include "ProcessShutdown.h"

// The host presents a native surface and brokers one approved package launch at a time.
class SurfaceHost final : public QDialog {
public:
    using Authorize = std::function<QStringList(const QString&)>;
    SurfaceHost(const dockpipe::native::Provider& provider, QWidget* parent, QString path, QString executable, QString directory, Authorize authorize);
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
    dockpipe::native::Provider provider;
    std::unique_ptr<dockpipe::native::Application> screen;
    QString program;
    Authorize authorize;
    QProcess *process = new QProcess(this);
    QByteArray output;
    bool overflow = false;
};
