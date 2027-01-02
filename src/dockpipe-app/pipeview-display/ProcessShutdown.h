#pragma once

#include <QCoreApplication>
#include <QProcess>
#include <QTimer>
#include <utility>

namespace pipeview {

inline constexpr qsizetype maximumResponseBytes = 40 * 1024 * 1024;

// Keep draining the child's pipes after its view closes. Closing stdin normally
// ends the launcher. The deadline also covers a child that ignores EOF.
inline void shutdownProcess(QProcess *&active, QObject *receiver)
{
    auto *child = std::exchange(active, nullptr);
    if (!child)
        return;

    child->disconnect(receiver);
    child->setParent(QCoreApplication::instance());
    if (child->state() == QProcess::NotRunning) {
        child->deleteLater();
        return;
    }

    QObject::connect(child, &QProcess::finished, child, &QObject::deleteLater);
    QObject::connect(child, &QProcess::errorOccurred, child, [child](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart)
            child->deleteLater();
    });

    child->closeReadChannel(QProcess::StandardOutput);
    child->closeReadChannel(QProcess::StandardError);
    child->closeWriteChannel();
    QTimer::singleShot(2000, child, &QProcess::kill);
}
}
