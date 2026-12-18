#pragma once

#include <QString>

class AccessScopePicker;
class QBoxLayout;
class QCheckBox;
class QLabel;

struct PairingPermission {
    QString id;
    QCheckBox *check;
    AccessScopePicker *scope;
    QBoxLayout *row;
    QLabel *issue;
};
