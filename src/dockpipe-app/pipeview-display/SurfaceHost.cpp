#include "SurfaceHost.h"
#include <QApplication>
#include <QClipboard>
#include <QKeyEvent>
#include <QPainter>

SurfaceHost::SurfaceHost(const dockpipe::native::Provider& spec,
    QWidget* parent,
    QString path,
    QString executable,
    QString directory,
    Authorize approve)
    : QDialog(parent),
      provider(spec),
      screen(spec.create(path.toStdString())),
      program(executable),
      authorize(std::move(approve))
{
    setWindowTitle(QString::fromStdString(spec.title));
    setMinimumSize(spec.minimumWidth, spec.minimumHeight);
    resize(spec.width, spec.height);
    setMouseTracking(true);
    setAttribute(Qt::WA_OpaquePaintEvent);

    process->setWorkingDirectory(directory);
    connect(process, &QProcess::readyReadStandardOutput, this, &SurfaceHost::collect);
    connect(process, &QProcess::readyReadStandardError, this, [this] {
        process->readAllStandardError();
    });

    connect(process, &QProcess::errorOccurred, this, [this](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart) {
            const auto reason = process->errorString();
            screen->failed(reason.toStdString());
            setAccessibleDescription(reason);
            update();
        }
    });

    connect(process, &QProcess::finished, this, &SurfaceHost::finish);
}

void SurfaceHost::finish(int code, QProcess::ExitStatus status)
{
    collect();

    try {
        if (status != QProcess::NormalExit)
            screen->failed("Package process crashed");
        else if (code != 0)
            screen->failed("Package exited with status " + std::to_string(code));
        else if (overflow)
            screen->failed("Package output exceeded 40 MiB");
        else
            screen->receive(output.toStdString());
    } catch (const std::exception&) {
        screen->failed("The package did not return a valid report.");
    }

    setAccessibleDescription(QString::fromStdString(screen->description()));
    update();
}

SurfaceHost::~SurfaceHost() {
    pipeview::shutdownProcess(process, this);
}

void SurfaceHost::collect() {
    const auto bytes = process->readAllStandardOutput();
    if (overflow)
        return;

    if (output.size() + bytes.size() > pipeview::maximumResponseBytes) {
        overflow = true;
        process->closeWriteChannel();
        return;
    }

    output.append(bytes);
}

void SurfaceHost::start(const QStringList& arguments) {
    output.clear();
    overflow = false;
    process->start(program, arguments);
}

void SurfaceHost::paintEvent(QPaintEvent*) {
    const auto& frame = screen->paint(width(), height(), devicePixelRatioF() > 1 ? 2 : 1);
    QImage image(reinterpret_cast<const uchar*>(frame.data), frame.width, frame.height,
                 frame.width * 4, QImage::Format_RGB32);

    QPainter painter(this);
    painter.drawImage(rect(), image);
}

void SurfaceHost::mouseMoveEvent(QMouseEvent* event) {
    screen->pointer(event->pos().x(), event->pos().y(), false);
    update();
}

void SurfaceHost::leaveEvent(QEvent*) {
    screen->pointer(-1, -1, false);
    update();
}

void SurfaceHost::mousePressEvent(QMouseEvent* event) {
    if (event->button() != Qt::LeftButton)
        return;

    screen->pointer(event->pos().x(), event->pos().y(), true);
    dispatch();
}

void SurfaceHost::wheelEvent(QWheelEvent* event) {
    auto delta = event->pixelDelta();
    if (delta.isNull())
        delta = event->angleDelta() / 4;

    if (event->modifiers() & Qt::ShiftModifier)
        delta = {delta.y(), 0};

    screen->scroll(-delta.x(), -delta.y());
    update();
}

bool SurfaceHost::focusNextPrevChild(bool forward) {
    screen->key(forward ? 9 : -9);
    update();
    return true;
}

void SurfaceHost::keyPressEvent(QKeyEvent* event) {
    switch (event->key()) {
    case Qt::Key_Left:
        screen->scroll(-30, 0);
        break;
    case Qt::Key_Right:
        screen->scroll(30, 0);
        break;
    case Qt::Key_Up:
        screen->scroll(0, -34);
        break;
    case Qt::Key_Down:
        screen->scroll(0, 34);
        break;
    case Qt::Key_Escape:
        screen->key(27);
        break;
    case Qt::Key_Backspace:
        screen->key(8);
        break;
    case Qt::Key_Return:
    case Qt::Key_Enter:
        screen->key(13);
        break;
    default:
        if (!event->text().isEmpty() && event->text().front().isPrint())
            screen->input(event->text().toStdString());
    }

    dispatch();
}

void SurfaceHost::dispatch() {
    const auto action = screen->takeAction();
    if (action == "copy") {
        QApplication::clipboard()->setText(QString::fromStdString(screen->clipboard()));
    } else if (!action.empty()) {
        if (provider.supports(provider.package, provider.surface, action) && process->state() == QProcess::NotRunning) {
            const auto arguments = authorize(QString::fromStdString(action));
            if (!arguments)
                screen->failed("Entry unavailable");
            else if (!arguments->isEmpty())
                start(*arguments);
        } else {
            screen->failed("Action unavailable or another launch is running");
        }
    }

    setAccessibleDescription(QString::fromStdString(screen->description()));
    update();
}
