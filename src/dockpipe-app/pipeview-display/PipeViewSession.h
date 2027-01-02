#pragma once

#include "Scene.h"
#include <QCloseEvent>
#include <QDialog>
#include <QScrollArea>
#include <QVBoxLayout>
#include <QKeyEvent>
#include <QMouseEvent>
#include <QPainter>
#include "ProcessShutdown.h"
#include <QWheelEvent>

// One authorized process per surface. The package owns the protocol and all UI state.
class SessionCanvas final : public QWidget {
public:
    SessionCanvas(const QString& program,
        const QString& directory,
        const QStringList& arguments,
        const QString& filter,
        QWidget* parent)
        : QWidget(parent), scene(filter.toStdString())
    {
        setMinimumSize(560, 540);
        setFocusPolicy(Qt::StrongFocus);
        setMouseTracking(true);

        process->setWorkingDirectory(directory);
        connect(process, &QProcess::started, this, [this] {
            dispatch();
        });

        connect(process, &QProcess::readyReadStandardOutput, this, &SessionCanvas::receiveResponse);
        connect(process, &QProcess::readyReadStandardError, this, [this] {
            process->readAllStandardError();
        });

        connect(process, &QProcess::errorOccurred, this, [this] {
            disconnectSession(process->errorString().toStdString());
        });

        connect(process, &QProcess::finished, this, [this] {
            disconnectSession("Session ended.");
        });

        auto launch = arguments;
        launch.insert(2, "--watch-stdin");
        process->start(program, launch);
    }

    ~SessionCanvas() override
    {
        pipeview::shutdownProcess(process, this);
    }

    bool canClose()
    {
        if (scene.busy()) {
            scene.key(27);
            update();
            return false;
        }

        return true;
    }

protected:
    void paintEvent(QPaintEvent*) override
    {
        QPainter painter(this);

        try {
            const auto& frame = scene.paint(width(), height(), devicePixelRatioF() > 1 ? 2 : 1);
            QImage image(reinterpret_cast<const uchar*>(frame.pixels.data()), frame.width,
                         frame.height, frame.width * 4, QImage::Format_RGB32);

            painter.drawImage(rect(), image);
            setAccessibleDescription(QString::fromStdString(scene.description()));
        } catch (const std::exception& error) {
            painter.drawText(rect(), Qt::AlignCenter, QString::fromUtf8(error.what()));
        }
    }

    void mousePressEvent(QMouseEvent* event) override
    {
        if (event->button() != Qt::LeftButton)
            return;

        setFocus();
        scene.pointer(event->pos().x(), event->pos().y(), true);
        dispatch();
    }

    void mouseMoveEvent(QMouseEvent* event) override
    {
        scene.pointer(event->pos().x(), event->pos().y(), false);
        update();
    }

    void leaveEvent(QEvent*) override
    {
        scene.pointer(-1, -1, false);
        update();
    }

    void wheelEvent(QWheelEvent* event) override
    {
        scene.scroll(-event->angleDelta().y());
        update();
    }

    bool focusNextPrevChild(bool forward) override
    {
        scene.key(forward ? 9 : -9);
        update();
        return true;
    }

    void keyPressEvent(QKeyEvent* event) override
    {
        switch (event->key()) {
        case Qt::Key_Enter:
        case Qt::Key_Return:
            scene.key(13);
            break;
        case Qt::Key_Escape:
            scene.key(27);
            break;
        case Qt::Key_Backspace:
            scene.key(8);
            break;
        case Qt::Key_Up:
        case Qt::Key_Down:
            scene.scroll(event->key() == Qt::Key_Up ? -1 : 1);
            break;
        default:
            if (!event->text().isEmpty() && event->text().front().isPrint())
                scene.input(event->text().toStdString());
        }

        dispatch();
    }

private:
    // A pending request owns exactly one newline-terminated response.
    void receiveResponse()
    {
        buffer += process->readAllStandardOutput();
        if (buffer.size() > pipeview::maximumResponseBytes) {
            disconnectSession("Session response exceeds the display limit.");
            return;
        }

        const auto lineEnd = buffer.indexOf('\n');
        if (lineEnd < 0)
            return;

        if (!scene.busy() || lineEnd + 1 != buffer.size()) {
            disconnectSession("Unexpected session response.");
            return;
        }

        scene.receive(buffer.toStdString());
        buffer.clear();
        dispatch();
    }

    void disconnectSession(const std::string& reason)
    {
        pipeview::shutdownProcess(process, this);
        buffer.clear();
        scene.fail(reason);
        scene.stop();
        update();
    }

    void dispatch()
    {
        if (process && process->state() == QProcess::Running) {
            const auto request = scene.request();
            if (!request.empty() && process->write(QByteArray::fromStdString(request) + '\n') < 0)
                disconnectSession("Unable to send session request.");
        }

        update();
    }

    SessionView scene;
    QProcess *process = new QProcess(this);
    QByteArray buffer;
};

// Keep the package's logical drawing area reachable on narrow embedded hosts.
class PipeViewSession final : public QDialog {
public:
    PipeViewSession(const QString& program,
        const QString& directory,
        const QStringList& arguments,
        const QString& filter,
        QWidget* parent)
        : QDialog(parent), canvas(new SessionCanvas(program, directory, arguments, filter, this))
    {
        setObjectName("pipeview-session");

        auto *viewport = new QScrollArea(this);
        viewport->setFrameShape(QFrame::NoFrame);
        viewport->setWidgetResizable(true);
        viewport->setWidget(canvas);

        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->addWidget(viewport);
        setFocusProxy(canvas);
        resize(1180, 740);
    }

protected:
    void closeEvent(QCloseEvent* event) override
    {
        if (!canvas->canClose()) {
            event->ignore();
            return;
        }

        QDialog::closeEvent(event);
    }

private:
    SessionCanvas *canvas;
};
