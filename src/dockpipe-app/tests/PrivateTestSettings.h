#pragma once

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QStandardPaths>
#include <QTemporaryDir>

inline void configurePrivateTestSettings(const QTemporaryDir &directory)
{
    const QByteArray home = QFile::encodeName(directory.path());
    qputenv("XDG_CONFIG_HOME", home);
#ifdef Q_OS_MACOS
    // Qt obtains its macOS preferences path from Foundation.
    qputenv("CFFIXED_USER_HOME", home);
#endif
}

inline bool hasPrivateAppConfig(const QTemporaryDir &directory)
{
    const QString root = QFileInfo(directory.path()).canonicalFilePath();
    QString config = QStandardPaths::writableLocation(QStandardPaths::AppConfigLocation);
    if (root.isEmpty() || !QDir::isAbsolutePath(config))
        return false;

    // The settings directory may be new. Resolve its nearest existing parent,
    // which also handles macOS paths spelled with or without the /private alias.
    while (!QFileInfo::exists(config)) {
        const QString parent = QFileInfo(config).absolutePath();
        if (parent == config)
            return false;
        config = parent;
    }

    const QString resolved = QFileInfo(config).canonicalFilePath();
    return resolved == root || resolved.startsWith(root + u'/');
}
