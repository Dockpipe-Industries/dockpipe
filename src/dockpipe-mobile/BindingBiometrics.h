#pragma once

#include <QByteArray>

QByteArray bindingPublicKey();
QByteArray signBindingApproval(const QByteArray &challenge);
