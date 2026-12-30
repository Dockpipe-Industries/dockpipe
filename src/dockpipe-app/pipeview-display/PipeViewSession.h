#pragma once

#include "Scene.h"
#include <QCloseEvent>
#include <QDialog>
#include <QKeyEvent>
#include <QMouseEvent>
#include <QPainter>
#include <QProcess>
#include <QWheelEvent>

// One authorized process per surface. The package owns the protocol and all UI state.
class PipeViewSession final : public QDialog {
public:
    PipeViewSession(const QString& program, const QString& directory, const QStringList& arguments,
                    const QString& filter, QWidget* parent)
        : QDialog(parent), scene(filter.toStdString())
    {
        setObjectName("pipeview-session");
        setMinimumSize(560, 540);
        resize(1180, 740);
        setFocusPolicy(Qt::StrongFocus);
        setMouseTracking(true);
        process.setWorkingDirectory(directory);
        connect(&process, &QProcess::started, this, [this] { dispatch(); });
        connect(&process, &QProcess::readyReadStandardOutput, this, [this] {
            buffer += process.readAllStandardOutput();
            if (buffer.size() > 40 * 1024 * 1024) {
                disconnectSession("Session response exceeds the display limit.");
                return;
            }
            const auto end = buffer.indexOf('\n');
            if (end < 0)
                return;
            if (!scene.busy() || end + 1 != buffer.size()) {
                disconnectSession("Unexpected session response.");
                return;
            }
            scene.receive(buffer.toStdString());
            buffer.clear();
            dispatch();
        });
        connect(&process, &QProcess::readyReadStandardError, this, [this] { process.readAllStandardError(); });
        connect(&process, &QProcess::errorOccurred, this, [this] {
            disconnectSession(process.errorString().toStdString());
        });
        connect(&process, &QProcess::finished, this, [this] {
            disconnectSession("Session ended.");
        });
        process.start(program, arguments);
    }

    ~PipeViewSession() override
    {
        process.disconnect(this);
        process.closeWriteChannel();
        if (process.state() != QProcess::NotRunning)
            process.waitForFinished(1000);
    }

protected:
    void closeEvent(QCloseEvent* event) override
    {
        if (scene.busy()) {
            scene.key(27);
            update();
            event->ignore();
            return;
        }
        QDialog::closeEvent(event);
    }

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
    void disconnectSession(const std::string& reason)
    {
        process.disconnect(this);
        process.closeWriteChannel();
        scene.fail(reason);
        scene.stop();
        update();
    }

    void dispatch()
    {
        if (process.state() == QProcess::Running) {
            const auto request = scene.request();
            if (!request.empty() && process.write(QByteArray::fromStdString(request) + '\n') < 0)
                disconnectSession("Unable to send session request.");
        }
        update();
    }

    SessionView scene;
    QProcess process;
    QByteArray buffer;
};
