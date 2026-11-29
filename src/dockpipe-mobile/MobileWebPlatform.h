#pragma once

#include <QString>
#include <QUrl>
#include <functional>

bool mobileWebViewAvailable();
void openMobileWebView(const QUrl &address, quint16 port, const QString &username,
                       const QString &password, std::function<void(QString)> closed);
void closeMobileWebView();
